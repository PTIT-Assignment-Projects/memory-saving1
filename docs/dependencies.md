# Dependencies

Nguyên tắc: mỗi dependency phải có lý do rõ ràng, pin phiên bản trong repo, không thêm thành phần chỉ để "cho đủ". Bảng dưới ghi rõ **vì sao cần** và **bỏ thì sao**.

## 1. Go module trực tiếp

| Dependency | Phiên bản | Vì sao cần | Nếu bỏ / thay thế |
| --- | --- | --- | --- |
| `github.com/jackc/pgx/v5` | v5.14.1 | Driver + `pgxpool` cho Postgres/Neon: pool giới hạn kết nối, kiểu dữ liệu phong phú, hiệu năng tốt, `pgconn.PgError` để nhận diện lỗi transient (Neon cold start). sqlc sinh code theo `pgx/v5`. | `database/sql` + `lib/pq` (lib/pq đang bảo trì, ít tính năng, không có pool tích hợp); pgx là lựa chọn chủ đạo hiện tại. |
| `github.com/pressly/goose/v3` | v3.30.2 | Chạy migration SQL nhúng (`embed.FS`) trong cùng binary, hỗ trợ Up/Down/transaction; lớp `platform/migrate` bọc goose để kiểm checksum + version. | Tự viết runner SQL (thêm code dễ lỗi), golang-migrate (cần CLI/không nhúng gọn bằng), Atlas (nặng, thêm toolchain). |
| `github.com/minio/minio-go/v7` | v7.4.1 | Client S3-compatible cho Backblaze B2 (và provider S3 khác nếu thêm sau này): presign PUT/GET, StatObject, GetObject stream; chạy được với RustFS/MinIO local. | `aws-sdk-go-v2` (nhiều module, binary lớn hơn, cấu hình presign dài dòng); tự ký SigV4 (dễ sai, không đáng). |
| `github.com/prometheus/client_golang` | v1.25.0 | Expose `/metrics` đúng định dạng Prometheus cho VictoriaMetrics; histogram/counter/gauge. | Tự viết text exposition (mất histogram/registry, dễ sai label); không đo được gì thì observability vô nghĩa. |
| `go.opentelemetry.io/otel` + `sdk` + `trace` + `exporters/otlp/otlptrace/otlptracehttp` | v1.48.0 | Tạo span HTTP server/client, propagation `traceparent` giữa các service, đưa `trace_id`/`span_id` vào log; sẵn sàng bật OTLP khi thêm Tempo. | Bỏ trace hoàn toàn: mất tương quan request giữa api/catalog/worker trong log; có thể thay bằng tự sinh request_id (đơn giản hơn nhưng không có span). Chọn OTel vì chuẩn và exporter đã có sẵn, chi phí runtime nhỏ. |
| `golang.org/x/crypto` | v0.62.0 | `argon2.IDKey` cho Argon2id (19 MiB, t=2, p=1). | Bcrypt/Scrypt trong `x/crypto` (bcrypt giới hạn 72 byte, scrypt không được OWASP khuyến nghị bằng Argon2id); không tự viết hash. |
| `golang.org/x/image` | v0.49.0 | Đăng ký decoder WebP (`_ "golang.org/x/image/webp"`) để `image.DecodeConfig` đọc kích thước ảnh WebP mà không cần CGO; JPEG/PNG dùng stdlib. | Bỏ WebP (giảm tính năng) hoặc dùng libwebp CGO (phá build tĩnh `CGO_ENABLED=0`, image distroless không có lib). |

### Thư viện chuẩn (không phải dependency ngoài)

`net/http` (ServeMux pattern Go 1.22+), `log/slog` (log JSON), `crypto/sha256`, `crypto/subtle`, `crypto/rand`, `image/jpeg`, `image/png`, `database/sql` (cho goose), `time/tzdata` (nhúng timezone `Asia/Ho_Chi_Minh` cho container distroless không có tzdata). Phía trình duyệt (React FE) dùng Web API có sẵn: `fetch`, Web Crypto (`crypto.subtle.digest`), `XMLHttpRequest` (progress upload), không thêm SDK ngoài.

### Indirect đáng chú ý

| Nhóm | Gồm | Nguồn |
| --- | --- | --- |
| pgx | `puddle/v2`, `pgpassfile`, `pgservicefile` | pool + parse DSN |
| minio-go | `klauspost/compress`, `klauspost/cpuid/v2`, `klauspost/crc32`, `minio/crc64nvme`, `minio/md5-simd`, `rs/xid`, `zeebo/xxh3`, `gopkg.in/ini.v1`, `dustin/go-humanize`, `google/uuid`, `philhofer/fwd`, `tinylib/msgp` | S3 client, nén/checksum, XML/ini |
| OTel | `grpc`, `protobuf`, `genproto`, `go-logr`, `cenkalti/backoff/v7`, `grpc-gateway` | OTLP HTTP exporter (kéo gRPC/proto) |
| Prometheus | `beorn7/perks`, `cespare/xxhash/v2`, `munnerz/goautoneg`, `prometheus/client_model`, `prometheus/common`, `prometheus/procfs` | client_golang |
| Khác | `golang.org/x/net`, `x/sys`, `x/text`, `x/sync`, `go.uber.org/multierr`, `go.yaml.in/yaml/v3`, `mfridman/interpolate` | goose, OTel, pgx |

Các indirect này đi kèm dependency trực tiếp, không được import trực tiếp trong code ứng dụng (kiểm tra bằng `go mod why`).

## 2. Frontend dependencies (Node/pnpm — chỉ build-time, không chạy trong cluster)

Frontend nằm ở `frontend/`, build tĩnh bằng Vite và deploy Vercel CDN; cluster k3s không có Node runtime (0 MiB RAM thêm). Pin trong `frontend/package.json` + `frontend/pnpm-lock.yaml`; CI dùng `pnpm install --frozen-lockfile`.

| Dependency | Phiên bản | Vì sao cần | Nếu bỏ / thay thế |
| --- | --- | --- | --- |
| `react` + `react-dom` | 19.2.8 | UI declarative, hệ sinh thái lớn, AntD 6 hỗ trợ React 19; yêu cầu của chủ dự án | Preact (nhỏ hơn nhưng lệch AntD), Vue/Svelte (không đáp ứng yêu cầu React); không dùng framework nào thì phải tự dựng UI |
| `antd` | `^6.6.5` (cài 6.7.5) | Component library đầy đủ (Form, DatePicker, Upload.Dragger, Image.PreviewGroup, Modal, message, locale `viVN`) — giảm công viết UI | MUI (bundle/theme khác, không đồng bộ PTIT), tự viết CSS (chậm, dễ lỗi accessibility); AntD là lựa chọn hợp lý cho app quản lý nhỏ |
| `@ant-design/icons` | `^6.3.4` | Bộ icon khớp AntD, tree-shake theo import | Icon thủ công/SVG rời (không đáng) |
| `dayjs` | `^1.11.19` | Xử lý ngày nhẹ (~2 KB), AntD DatePicker dùng dayjs sẵn nên không thêm lib trùng | date-fns/Luxon (thêm bundle, AntD vẫn cần dayjs); tự format chuỗi (dễ sai timezone) |
| `vite` + `@vitejs/plugin-react` | 8.2.1 + 6.0.5 | Dev server HMR, proxy `/api` sang gateway local, build static tối ưu | Webpack/CRA (chậm, CRA deprecated), Next.js (SSR không cần cho app riêng tư, thêm server runtime) |
| `typescript` + `@types/react`, `@types/react-dom`, `@types/node` | 6.0.3 + 19.2.18 / 19.2.4 / 24.13.3 | Typecheck `tsc -b` trong build/CI, bắt lỗi contract API sớm | JavaScript thuần (mất type safety; yêu cầu là TypeScript) |
| `pnpm` | 12.29.0 (`packageManager`) | Lockfile chặt, cài nhanh, tiết kiệm disk; CI `--frozen-lockfile` | npm/yarn (khác lockfile, chậm hơn; pnpm là chuẩn của Vercel cho monorepo FE) |
| Node.js | 24.x (CI + Vercel); local đã test 26.15.1 | Runtime build/dev của Vite/TypeScript | Vite 8 yêu cầu Node 20.19+/22.12+; chọn 24 LTS khớp Vercel và CI, local dùng bản mới hơn vẫn build pass |
| Vercel (managed hosting) | — | CDN tĩnh, tự build từ Git, rewrite `/api` same-origin (cookie first-party), preview deployment | Cloudflare Pages/Netlify (cũng cần rewrite tương tự); nhúng `dist/` vào image Go (1 deploy nhưng mất CDN, đổi FE phải build/push image + ArgoCD sync) |

## 3. Công cụ dev / CI

| Công cụ | Phiên bản | Dùng ở đâu | Vì sao |
| --- | --- | --- | --- |
| Go | 1.27.5 (go.mod) | build/test/CI | Binary tĩnh, embed, ServeMux pattern, slog; toolchain có sẵn trên CI qua `go-version-file` |
| Node.js | 24.x | local dev, CI job `frontend`, Vercel | Vite 8 + TypeScript 6; không có Node runtime trong cluster |
| pnpm | 12.29.0 (`packageManager`) | local dev, CI job `frontend`, Vercel | Lockfile `frontend/pnpm-lock.yaml`; CI dùng `--frozen-lockfile` |
| Vercel | managed | deploy frontend static | CDN + rewrite `/api` → gateway; không tính vào RAM cluster; cấu hình project trên dashboard Vercel (không GitOps) |
| sqlc | v1.32.0 (prebuilt trong CI) | dev + CI job `sqlc` | Sinh code type-safe từ SQL + migration; CI diff đảm bảo code khớp query. Không cần runtime |
| kubectl | stable (CI tự tải nếu thiếu) | CI `kubectl kustomize` | Render Kustomize không cần Helm |
| kubeconform | v0.7.0 | dev (không bắt buộc trong CI) | Validate manifest theo JSON schema K8s; đã dùng 14/14 + 27/27 valid |
| cloudflared | do người vận hành tự cài/chạy | host (ngoài repo) | Cloudflare Tunnel đưa domain public về Traefik; repo chỉ có Ingress HTTP + docs, không quản lý token/tunnel. ~20–40 MiB RAM host |
| mkcert | tuỳ chọn | `scripts/mkcert-local.sh` | TLS nội bộ khi không dùng Cloudflare Tunnel (fallback); đường chính dùng HTTPS của Cloudflare edge |
| b2 CLI | tuỳ chọn | đặt CORS bucket B2 | Có thể thay bằng dashboard/S3 PutBucketCors |
| k3s | kênh stable (script cài) | cluster | Nhẹ, có sẵn Traefik/CoreDNS/local-path/metrics-server |
| ArgoCD | v3.6.7 | cluster | GitOps app-of-apps; cài bằng manifest pin, không Helm |
| Docker | — | dev + CI build image | Build đa tầng; CI dùng buildx |

## 4. Container images

| Image | Tag pin | Vai trò | Vì sao chọn | RAM thực tế/limit |
| --- | --- | --- | --- | --- |
| `golang:1.27-alpine` | build stage | Build binary | Nhỏ, có Go 1.27; chỉ dùng lúc build | — |
| `gcr.io/distroless/static-debian12:nonroot` | runtime | Chạy `/kyuc` | Không shell/package manager, có CA certs, user 65532 sẵn; image 26.3 MB | tiến trình Go ~20–60 MiB |
| `postgres:17-alpine` | dev + CI service | DB local/test | Cùng major với Neon (Postgres 17), nhẹ | ~30–50 MiB local |
| `rustfs/rustfs:1.0.5` | dev | S3 local thay Backblaze B2 | Nhẹ, S3-compatible, có CORS; không bắt buộc ở cluster | ~30–60 MiB local |
| `victoriametrics/victoria-metrics:v1.159.0` | observability | TSDB + scrape | Single binary, RAM thấp hơn Prometheus | 96→256 MiB |
| `victoriametrics/victoria-logs:v1.57.0` | observability | Logs | Single binary, nhận Loki push, nhẹ hơn Loki | 64→192 MiB |
| `grafana/alloy:v1.23.0` | observability | Thu log pod | Discovery qua K8s API, không hostPath; thay Promtail | 64→160 MiB |
| `grafana/grafana:13.4.1` + plugin `victoriametrics-logs-datasource@0.36.1` | observability | Dashboard + alert + logs UI | Datasource Prometheus + plugin logs VictoriaMetrics; alerting có sẵn | 96→256 MiB |
| `registry.k8s.io/kube-state-metrics/kube-state-metrics:v2.21.0` | observability | Metrics K8s | Cần cho restart/OOM/deployment; chính thức | 32→96 MiB |
| ArgoCD `quay.io/argoproj/argocd:v3.6.7` (+ redis, dex từ manifest) | cluster | GitOps | Pin v3.6.7; đã scale notifications/applicationset 0 | 448 MiB request / 800 MiB limit |

Ghi chú pin: tag image được pin chính xác trong manifest/Dockerfile; chưa pin digest (`@sha256:...`) vì cần cập nhật thủ công khi đổi registry mirror — M2 có thể thêm digest cho image app và observability. Không dùng tag `:latest` cho app.

## 5. Dependencies bị loại có chủ đích

| Thứ | Vì sao không dùng |
| --- | --- |
| Redis / Kafka / NATS / RabbitMQ | Thêm pod 50 MiB–1 GB, vận hành phức tạp; outbox + Postgres queue đủ ([ADR 0003](adr/0003-outbox-job-queue-postgres.md)) |
| Prometheus + Alertmanager | RAM cao hơn VM + Grafana Alerting ([ADR 0004](adr/0004-observability-stack.md)) |
| Loki / Promtail | RAM cao hơn VictoriaLogs / Alloy |
| Tempo / Jaeger | +150–300 MiB; M1 chỉ cần `trace_id` trong log |
| Helm / Helm controller | Không cần templating cho 1 môi trường; Kustomize native với ArgoCD ([ADR 0005](adr/0005-kustomize-vs-helm.md)) |
| cert-manager / Let's Encrypt | TLS kết thúc ở Cloudflare edge qua Cloudflare Tunnel; không cần cert trong cluster ([ADR 0009](adr/0009-cloudflare-tunnel.md)) |
| ArgoCD Image Updater | +pod + quyền registry; CI bump tag đủ ([ADR 0006](adr/0006-gitops-image-tag-bump.md)) |
| Sealed Secrets / SOPS (M1) | Script tạo Secret thủ công đủ cho 1 người; xem lại M2 ([ADR 0007](adr/0007-secrets.md)) |
| Next.js / SSR Node runtime | App riêng tư sau đăng nhập không cần SSR/SEO; thêm server runtime/serverless, phức tạp cookie/rewrite. React SPA tĩnh trên Vercel là đủ ([ADR 0010](adr/0010-react-antd-vercel.md)) |
| Nhúng React build vào image Go (M1) | Vẫn cần Node build trong CI; image Go to hơn; mỗi lần đổi FE phải build/push image + ArgoCD sync, không có CDN. Chọn Vercel + rewrite same-origin; Go SSR đã bỏ ([ADR 0010](adr/0010-react-antd-vercel.md), [ADR 0011](adr/0011-remove-go-ssr.md)) |
| Redux/Zustand, react-router, axios, react-query, Tailwind | M1 chỉ có 2 màn hình, state cục bộ + `fetch` + AntD đủ; thêm dependency không cần thiết. Khi M2–M4 phức tạp mới cân nhắc |
| PWA plugin cho React (M1) | PWA cũ đã bỏ cùng Go SSR; React FE chưa cần offline/manifest ở M1 — cân nhắc M2 |
| ORM (GORM/Ent) | sqlc sinh code rõ ràng, không magic, không reflection |
| Framework HTTP (gin/echo/chi) | `net/http` ServeMux Go 1.22+ đủ pattern/middleware; giảm dependency |
| lib/pq, aws-sdk-go-v2, bcrypt | pgx, minio-go, Argon2id phù hợp hơn (bảng trên) |
