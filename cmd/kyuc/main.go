package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"os/signal"
	"strings"
	"syscall"
	_ "time/tzdata"

	"kyuc/internal/catalog"
	"kyuc/internal/gateway"
	"kyuc/internal/media"
	"kyuc/internal/platform/logging"
	"kyuc/internal/platform/migrate"
	"kyuc/internal/searchbackup"
)

var (
	version = "dev"
	commit  = "unknown"
)

func main() {
	os.Exit(run())
}

func usage() {
	fmt.Fprintf(os.Stderr, `kyuc %s — Ký Ức (một binary, nhiều subcommand)

Usage:
  kyuc api             REST API + auth + presigned upload (gateway)
  kyuc catalog         Catalog service nội bộ (schema catalog)
  kyuc worker          Media worker: verify hash/EXIF, hàng đợi Postgres (schema media)
  kyuc search-backup   Search/backup service (schema search_backup, M5)
  kyuc migrate         Chạy migration goose nhúng (--service gateway|catalog|media|search-backup|all [--down-to N])
  kyuc createuser      Tạo user hoặc đặt lại mật khẩu (--email, --name; mật khẩu từ KYUC_ADMIN_PASSWORD hoặc stdin)
  kyuc version         In version/commit

Đọc cấu hình từ biến môi trường KYUC_*; xem .env.example và docs/runbook.md.
`, version)
}

func run() int {
	if len(os.Args) < 2 {
		usage()
		return 2
	}
	cmd := os.Args[1]
	if cmd == "help" || cmd == "-h" || cmd == "--help" {
		usage()
		return 0
	}
	if cmd == "version" {
		fmt.Printf("kyuc %s (%s)\n", version, commit)
		return 0
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var err error
	switch cmd {
	case "api":
		err = gateway.Run(ctx, version)
	case "catalog":
		err = catalog.Run(ctx, version)
	case "worker":
		err = media.Run(ctx, version)
	case "search-backup":
		err = searchbackup.Run(ctx, version)
	case "migrate":
		err = runMigrate(ctx, os.Args[2:])
	case "createuser":
		err = runCreateUser(ctx, os.Args[2:])
	default:
		usage()
		return 2
	}
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return 0
		}
		fmt.Fprintf(os.Stderr, "kyuc %s: %v\n", cmd, err)
		return 1
	}
	return 0
}

type migrationTarget struct {
	name   string
	env    string
	schema string
	fsys   fs.FS
}

func runMigrate(ctx context.Context, args []string) error {
	fl := flag.NewFlagSet("migrate", flag.ContinueOnError)
	service := fl.String("service", "all", "gateway|catalog|media|search-backup|all")
	downTo := fl.Int64("down-to", -1, "rollback về version này (0 = down toàn bộ); bỏ trống để migrate up")
	if err := fl.Parse(args); err != nil {
		return err
	}
	all := []migrationTarget{
		{name: "gateway", env: "KYUC_GATEWAY_DATABASE_URL", schema: "gateway", fsys: gateway.Migrations()},
		{name: "catalog", env: "KYUC_CATALOG_DATABASE_URL", schema: "catalog", fsys: catalog.Migrations()},
		{name: "media", env: "KYUC_MEDIA_DATABASE_URL", schema: "media", fsys: media.Migrations()},
		{name: "search-backup", env: "KYUC_SEARCH_BACKUP_DATABASE_URL", schema: "search_backup", fsys: searchbackup.Migrations()},
	}
	var targets []migrationTarget
	switch strings.TrimSpace(*service) {
	case "all":
		targets = all
	default:
		for _, t := range all {
			if t.name == strings.TrimSpace(*service) {
				targets = append(targets, t)
			}
		}
		if len(targets) == 0 {
			return fmt.Errorf("unknown service %q (want gateway|catalog|media|search-backup|all)", *service)
		}
	}
	log := logging.New("migrate", version, "info")
	for _, t := range targets {
		dsn := strings.TrimSpace(os.Getenv(t.env))
		if dsn == "" {
			return fmt.Errorf("%s is required to migrate %s", t.env, t.name)
		}
		if *downTo >= 0 {
			if err := migrate.DownTo(ctx, dsn, t.schema, t.name, t.fsys, *downTo, log); err != nil {
				return err
			}
			continue
		}
		if _, err := migrate.Up(ctx, dsn, t.schema, t.name, t.fsys, log); err != nil {
			return err
		}
	}
	return nil
}

func runCreateUser(ctx context.Context, args []string) error {
	fl := flag.NewFlagSet("createuser", flag.ContinueOnError)
	email := fl.String("email", "", "email đăng nhập")
	name := fl.String("name", "", "tên hiển thị (tuỳ chọn)")
	if err := fl.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(*email) == "" {
		return errors.New("--email is required")
	}
	password := os.Getenv("KYUC_ADMIN_PASSWORD")
	if password == "" {
		fmt.Fprint(os.Stderr, "Password (visible input; or set KYUC_ADMIN_PASSWORD / pipe via stdin): ")
		line, err := bufio.NewReader(os.Stdin).ReadString('\n')
		if err != nil && len(line) == 0 {
			return fmt.Errorf("read password: %w", err)
		}
		password = strings.TrimRight(line, "\r\n")
	}
	if password == "" {
		return errors.New("password is required (set KYUC_ADMIN_PASSWORD or pipe via stdin)")
	}
	id, err := gateway.CreateUser(ctx, *email, *name, password)
	if err != nil {
		return err
	}
	fmt.Printf("user ready: %s (%s)\n", id, strings.ToLower(strings.TrimSpace(*email)))
	return nil
}
