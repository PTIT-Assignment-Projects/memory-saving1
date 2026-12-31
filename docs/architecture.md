# Kiến trúc Ký Ức

## 1. Mục tiêu và ràng buộc

| Ràng buộc | Cách xử lý |
| --- | --- |
| Một máy k3s **7.6 GB RAM**, 1 node | 4 service Go tối đa, 1 binary/1 image, Kustomize, observability nhẹ; tổng request ~1 GiB, idle dự kiến < 2.2 GiB |
| Neon **Free** (scale-to-zero sau ~5 phút, 0.25 vCPU, ~1 GB storage) | Pool ≤ 5 kết nối/service (cấu hình K8s 4/4/2/1), `MinConns=0`, không query nền, không ping DB định kỳ, outbox/worker ngủ 10 phút khi rỗng |
| Backblaze B2 **Free** 10 GB (không dùng Cloudflare R2) | Ảnh gốc lưu object storage, không lưu trong Postgres; cấu hình chỉ provider `b2`, soft cap 90% dùng cho alert hạn mức |
| Ảnh gốc **không mất, không đổi** | Object key bất biến theo SHA-256 (`originals/sha256/aa/bb/<sha>.<ext>`), dedupe theo sha256, verify lại hash + EXIF trong worker |
| Upload ảnh lớn không tốn RAM pod / băng thông DB | Browser PUT trực tiếp lên Backblaze B2 bằng presigned URL; pod chỉ ký URL, không proxy bytes |
| Secrets không nằm trong Git | K8s Secret tạo thủ công bằng `scripts/create-secrets.sh`; repo chỉ có placeholder |
| Deploy lặp lại được, rollback được | GitOps ArgoCD app-of-apps, image tag bất biến `sha-<7>` do CI commit, migration Job là PreSync hook, expand-contract |
| Public domain không mở inbound port / không cert trong cluster | Cloudflare Tunnel (cloudflared trên host) + Ingress Traefik chỉ HTTP cho API/Grafana/ArgoCD; TLS/DNS ở Cloudflare edge; FE trên Vercel custom domain; hostname theo service `memory-saving-test1-<service>.vucongtuanduong.dpdns.org` ([ADR 0009](adr/0009-cloudflare-tunnel.md)) |
| Giao diện hiện đại, không thêm RAM cluster | React 19 + TypeScript + Ant Design 6 build tĩnh, deploy Vercel CDN; rewrite `/api` same-origin về gateway; 0 MiB cluster, không Node runtime trong cluster; Go SSR đã bỏ ([ADR 0010](adr/0010-react-antd-vercel.md), [ADR 0011](adr/0011-remove-go-ssr.md)) |

## 2. Sơ đồ thành phần

```mermaid
flowchart TB
  subgraph Browser["Trình duyệt — React SPA (Vercel)"]
    Page["React 19 + AntD 6<br/>Web Crypto SHA-256"]
  end

  Vercel["Vercel CDN<br/>memory-saving-test1-fe...<br/>rewrite /api/:path*"]
  CF["Cloudflare edge<br/>TLS · DNS · WAF · Access<br/>*.vucongtuanduong.dpdns.org"]
  CFD["cloudflared trên host<br/>tunnel outbound · ~20–40 MiB"]

  subgraph K3s["k3s single node 7.6 GB"]
    Traefik["Traefik Ingress<br/>entrypoint web :80<br/>api · grafana · argocd hosts"]

    subgraph NSKyuc["namespace kyuc"]
      API["kyuc-api (gateway)<br/>:8080 · auth, API, presign, BFF"]
      CAT["kyuc-catalog<br/>:8080 · memories, assets, outbox"]
      WRK["kyuc-worker (media)<br/>:8080 · job queue + verify"]
      SB["kyuc-search-backup<br/>:8080 · placeholder M5"]
    end

    ARGO["ArgoCD<br/>argocd-server:80 (insecure HTTP)<br/>namespace argocd"]

    subgraph NSObs["namespace observability"]
      VM["VictoriaMetrics<br/>:8428 · TSDB + scraper"]
      VL["VictoriaLogs<br/>:9428 · logs"]
      AL["Grafana Alloy<br/>:12345 · pod logs"]
      GF["Grafana<br/>:3000 · dashboard + alert"]
      KSM["kube-state-metrics<br/>:8080"]
    end
  end

  subgraph Neon["Neon Postgres (1 database, 4 schema, 4 role)"]
    SG[("gateway<br/>users, sessions")]
    SC[("catalog<br/>assets, asset_locations,<br/>memories, people, places, tags,<br/>outbox_events")]
    SM[("media<br/>jobs, job_attempts")]
    SS[("search_backup<br/>backup_runs, quota_snapshots")]
  end

  B2[("Backblaze B2<br/>bucket kyuc-originals")]

  Page -->|"GET tĩnh"| Vercel
  Page -->|"HTTPS /api/* same-origin"| Vercel -->|"rewrite /api"| CF -->|"tunnel (outbound QUIC/HTTP2)"| CFD -->|"HTTP http://127.0.0.1:80"| Traefik --> API
  Page -.->|"direct API mode (tuỳ chọn)"| CF
  Traefik -.->|"host ...-grafana (Access)"| GF
  Traefik -.->|"host ...-argocd (Access)"| ARGO
  Page -->|"PUT/GET presigned URL"| B2
  API -->|"HTTP/JSON + X-Kyuc-Internal-Token"| CAT
  API --> SG
  API -->|"ký presigned URL (có credentials)"| B2
  CAT --> SC
  CAT -->|"POST /internal/events (outbox)"| WRK
  WRK --> SM
  WRK -->|"GET object + verify SHA-256/EXIF"| B2
  WRK -->|"GET/PATCH /internal/assets/{id}"| CAT
  SB --> SS
  AL -->|"Kubernetes API → pod logs"| VL
  VM -->|"scrape /metrics 15s"| API
  VM --> CAT
  VM --> WRK
  VM --> SB
  VM --> KSM
  GF --> VM
  GF --> VL
```

### 2.1 Edge: Cloudflare Tunnel

- **Browser → Cloudflare edge** bằng HTTPS (TLS kết thúc ở Cloudflare); **cloudflared trên host** mở kết nối outbound tới Cloudflare (không mở inbound port, không cần IP tĩnh), nhận request rồi chuyển tiếp HTTP tới **Traefik** (`http://127.0.0.1:80` qua ServiceLB, hoặc NodePort/port-forward 30566 nếu VM chặn).
- **Ingress chỉ HTTP** (`ingressClassName: traefik`, annotation `router.entrypoints: web`, không có `tls:`); không cert-manager, không cert trong cluster. Mỗi service một hostname:
  - API gateway: `memory-saving-test1-api.vucongtuanduong.dpdns.org` → `kyuc-api:8080` (`deploy/k8s/overlays/local/ingress.yaml`); `GET /` redirect 302 sang FE (`KYUC_FRONTEND_URL`).
  - Grafana: `memory-saving-test1-grafana.vucongtuanduong.dpdns.org` → `grafana:3000` (`deploy/k8s/observability/grafana/ingress.yaml`), `GF_SERVER_ROOT_URL`/`GF_SERVER_DOMAIN` đặt theo hostname.
  - ArgoCD: `memory-saving-test1-argocd.vucongtuanduong.dpdns.org` → `argocd-server:80` (`deploy/argocd/ingress.yaml`), `install.sh` đặt `ARGOCD_SERVER_INSECURE=true` để Traefik nói HTTP.
  - FE: `memory-saving-test1-fe.vucongtuanduong.dpdns.org` → Vercel custom domain (Cloudflare DNS CNAME, không qua Traefik).
  - Cloudflare phải giữ nguyên `Host` header (= public hostname, không đổi Origin Host Header).
- **Upload ảnh không qua tunnel/Cloudflare**: presigned PUT/GET đi thẳng browser → Backblaze B2 (theo [ADR 0002](adr/0002-presigned-direct-upload.md)), nên giới hạn request body của Cloudflare không ảnh hưởng. Bucket CORS phải chứa origin FE `https://memory-saving-test1-fe...`, `http://localhost:5173` khi dev, và preview domain nếu upload trên preview.
- **Web Crypto** cần secure context: browser thấy `https://memory-saving-test1-fe...` nên có `crypto.subtle`; local dev dùng `http://localhost:5173` cũng là secure context.
- **Cloudflare Access bắt buộc cho Grafana/ArgoCD**; với API host nếu bật Access phải bypass `/api/*` cho Vercel rewrite (hoặc dùng direct API mode). ArgoCD insecure chỉ an toàn khi hostname được Access bảo vệ — xem [cloudflare-tunnel.md](cloudflare-tunnel.md) mục 5.
- Đánh đổi: tunnel là single point of failure (lỗi 1033 khi cloudflared chết), token tunnel phải giữ bí mật, Cloudflare nằm trong trust boundary. Chi tiết + troubleshooting: [docs/cloudflare-tunnel.md](cloudflare-tunnel.md), [ADR 0009](adr/0009-cloudflare-tunnel.md).

### 2.2 Frontend: React SPA trên Vercel

- **Giao diện duy nhất**: `frontend/` (React 19 + TypeScript 6 + Vite 8 + Ant Design 6) build tĩnh ra `dist/`, deploy trên **Vercel CDN** với custom domain `https://memory-saving-test1-fe.vucongtuanduong.dpdns.org`. Trình duyệt gọi `/api/*` same-origin trên domain FE; `frontend/vercel.json` rewrite `/api/:path*` → `https://memory-saving-test1-api.vucongtuanduong.dpdns.org/api/:path*` (qua Cloudflare Tunnel → Traefik → `kyuc-api`). Cookie session `HttpOnly` + `SameSite=Lax` là first-party, **không cần CORS gateway** khi `KYUC_FRONTEND_ORIGINS` rỗng.
- **Upload ảnh** vẫn đi trực tiếp browser → Backblaze B2 bằng presigned URL (không qua Vercel/tunnel); bucket CORS phải chứa origin FE `https://memory-saving-test1-fe...`, `http://localhost:5173` (và preview domain nếu dùng).
- **API gateway không phục vụ HTML**: Go SSR (`web/`, template/static/PWA) đã bỏ ([ADR 0011](adr/0011-remove-go-ssr.md)); `GET /` trên API host redirect 302 sang `KYUC_FRONTEND_URL`, các đường dẫn `/login`, `/day/*`, `/static/*` trả 404.
- **Direct API (tuỳ chọn)**: đặt `VITE_API_BASE_URL=https://memory-saving-test1-api...` trên Vercel + `KYUC_FRONTEND_ORIGINS=https://memory-saving-test1-fe...` trên gateway; gateway bật CORS có credentials, cookie tự chuyển `SameSite=None` (bắt buộc HTTPS). Đánh đổi: cookie cross-site dễ bị trình duyệt chặn hơn rewrite same-origin.
- **RAM cluster**: 0 MiB thêm; Vercel chỉ phục vụ file tĩnh, không chạy code backend. Chi tiết + đánh đổi: [docs/frontend.md](frontend.md), [ADR 0010](adr/0010-react-antd-vercel.md).

## 3. Bốn service và data ownership

Một binary `kyuc` (`cmd/kyuc/main.go`) với các subcommand `api`, `catalog`, `worker`, `search-backup`, `migrate`, `createuser`, `version`. Một image duy nhất, 4 Deployment.

| Service | Subcommand | Schema sở hữu | Vai trò | RAM req/limit |
| --- | --- | --- | --- | --- |
| `kyuc-api` | `api` | `gateway` | Đăng nhập (Argon2id + session cookie), API BFF cho React SPA, ký presigned PUT/GET, rate limit login, `GET /` redirect sang FE, CORS tuỳ chọn | 64 / 256 MiB |
| `kyuc-catalog` | `catalog` | `catalog` | Nguồn sự thật của memories/assets/people/places/tags; dedupe sha256; Storage Router chọn provider; outbox dispatcher | 48 / 192 MiB |
| `kyuc-worker` | `worker` | `media` | Hàng đợi job (`FOR UPDATE SKIP LOCKED`), verify SHA-256 + EXIF/GPS/kích thước ảnh, PATCH kết quả về catalog | 64 / 256 MiB |
| `kyuc-search-backup` | `search-backup` | `search_backup` | Placeholder M5: health/metrics + migration sẵn; M5 thêm backup, kiểm tra khôi phục, search | 32 / 128 MiB |

**Quy tắc:** không service nào đọc/ghi bảng của schema khác. Mỗi service có role Postgres riêng và DSN riêng (`KYUC_<SVC>_DATABASE_URL`); code đặt `search_path` cố định theo schema của mình (`internal/platform/db`). `migrate --service <svc>` chỉ chạy migration của service đó.

**Vì sao `jobs` nằm ở schema `media` mà không phải `catalog`?** Prompt liệt kê `jobs` trong nhóm bảng catalog, nhưng nếu đặt ở `catalog` thì worker sẽ ghi bảng `catalog.jobs` (vi phạm data ownership, cần cấp quyền chéo schema) hoặc catalog phải tự quản lý hàng đợi thay worker. Chọn đặt `jobs`/`job_attempts` trong schema `media` để mỗi bảng có đúng một chủ sở hữu; `catalog.outbox_events` vẫn là nguồn phát sự kiện duy nhất. Đánh đổi: worker có 2 kết nối logic (schema `media` + gọi HTTP catalog), chấp nhận được vì HTTP nội bộ đã có sẵn.

**Vì sao tách `api` và `catalog`?** Auth/session/presign là tầng edge, thay đổi thường xuyên và cần rate limit; catalog là dữ liệu nghiệp vụ, cần transaction và outbox. Tách giúp schema độc lập, nhưng chỉ 2 pod và 1 chặng HTTP nội bộ (timeout 2s, 2 retry, breaker 5 lỗi/10s). Không tách thêm service nào khác ở M1 để giữ RAM và độ phức tạp thấp.

## 4. Giao tiếp giữa các service

### 4.1 Đồng bộ — HTTP/JSON nội bộ

- Chỉ qua ClusterIP (`http://kyuc-catalog:8080`, `http://kyuc-worker:8080`), không expose ra ngoài.
- Header `X-Kyuc-Internal-Token` (so sánh constant-time) cho mọi route `/internal/*`; thiếu/sai → 401.
- `traceparent` W3C được truyền tiếp; log JSON có `trace_id`, `span_id`.
- `api → catalog`: timeout 2s, retry 2 lần với backoff cho lỗi transient/idempotent, circuit breaker 5 lỗi liên tiếp mở 10s. Khi breaker mở → 503 nhanh thay vì treo.
- `catalog → worker`: timeout 3s, không retry ở tầng client (outbox tự retry theo `next_attempt_at`).
- `worker → catalog`: timeout + retry, các thao tác idempotent (`GET asset`, `PATCH verification`).
- Hợp đồng DTO nằm trong `internal/contracts` (có test round-trip JSON), không dùng gRPC/protobuf ở M1 vì 4 service, traffic thấp, JSON dễ debug và không thêm dependency/codegen.

### 4.2 Bất đồng bộ — transactional outbox + Postgres job queue

```mermaid
sequenceDiagram
  autonumber
  participant B as Browser
  participant API as kyuc-api
  participant CAT as kyuc-catalog
  participant DB as Neon schema catalog
  participant W as kyuc-worker
  participant MDB as Neon schema media
  participant S3 as Backblaze B2
  participant ST as Neon schema gateway

  B->>API: POST /api/v1/auth/login
  API->>ST: SELECT user by lower(email)
  API->>API: Argon2id verify (19 MiB, t=2, p=1)
  API->>ST: INSERT session (lưu SHA-256 của token)
  API-->>B: Set-Cookie HttpOnly Secure SameSite=Lax

  B->>B: SHA-256 ảnh bằng Web Crypto
  B->>API: POST /api/v1/assets/presign {sha256, mime, size, filename}
  API->>CAT: POST /internal/assets/claim
  CAT->>DB: dedupe theo sha256, chọn provider theo quota/soft cap, INSERT asset + asset_locations
  CAT-->>API: asset_id, provider, object_key, upload_required
  API-->>B: upload_url (presigned PUT, ký Content-Type), expires_at

  B->>S3: PUT trực tiếp bytes (XHR progress)
  B->>API: POST /api/v1/assets/{id}/complete {size_bytes}
  API->>S3: StatObject (object phải tồn tại)
  API->>CAT: POST /internal/assets/{id}/complete
  CAT->>DB: UPDATE asset ready + INSERT outbox asset.uploaded (cùng transaction)
  CAT-->>API: asset ready
  API-->>B: 200

  loop Outbox dispatcher (Notify sau commit, fallback 10 phút)
    CAT->>W: POST /internal/events (idempotent theo event_id)
    W->>MDB: INSERT jobs ... ON CONFLICT (event_id) DO NOTHING
  end

  loop Worker loop (Notify hoặc fallback 10 phút)
    W->>MDB: claim job FOR UPDATE SKIP LOCKED
    W->>S3: GET object (stream)
    W->>W: tính SHA-256, đọc EXIF/GPS/dimensions (buffer 512 KiB đầu)
    W->>CAT: PATCH /internal/assets/{id}/verification
    CAT->>DB: UPDATE asset verified + taken_at, camera, gps, width, height
    W->>MDB: UPDATE job done (hoặc backoff / dead)
  end

  B->>API: POST /api/v1/memories {date, note, asset_ids}
  API->>CAT: POST /internal/memories (asset phải ready/verified)
  CAT->>DB: INSERT memory + memory_assets
  API-->>B: 201
  B->>API: GET /api/v1/memories?date=YYYY-MM-DD (React SPA)
  API->>CAT: GET /internal/memories?date=...
  CAT->>DB: SELECT theo memories_date_idx
  API->>API: ký presigned GET (15 phút) cho từng ảnh
  API-->>B: JSON
```

**Outbox (`catalog.outbox_events`)**
- Ghi cùng transaction với thay đổi dữ liệu → không mất event khi crash.
- Dispatcher claim batch (`FOR UPDATE SKIP LOCKED`), gửi HTTP, thành công đánh `published_at`; lỗi tăng `attempts`, `next_attempt_at = now + min(5s × 2^(n-1), 5m)`. Không có giới hạn dead-letter cứng ở outbox (event được giữ để không mất), lỗi kéo dài hiện qua `kyuc_outbox_pending` + log; worker idempotent theo `event_id`.
- Sau khi commit, dispatcher được `Notify()` qua channel để xử lý ngay (độ trễ ~ms). Khi hết việc, ngủ `KYUC_OUTBOX_IDLE_FALLBACK=10m` (dài hơn ngưỡng scale-to-zero 5 phút của Neon).
- Vì sao không dùng Redis/Kafka/NATS: thêm pod tốn RAM (Redis ~50–100 MiB) hoặc dịch vụ ngoài; Postgres đã có mặt và outbox đủ cho lưu lượng cá nhân. Đánh đổi: dispatcher polling nhẹ mỗi 10 phút khi rỗng và ngay khi có Notify; nếu traffic tăng vẫn scale ngang được nhờ `SKIP LOCKED`.

**Job queue (`media.jobs`)**
- `event_id UNIQUE` → enqueue idempotent; worker claim `status='queued' AND run_at <= now()` bằng `FOR UPDATE SKIP LOCKED`.
- Retry backoff `10s × 2^(attempt-1)` cap 10 phút; hết `max_attempts` (5) → `status='dead'`, ghi `job_attempts`, tăng `kyuc_jobs{status="dead"}` → alert `Media job dead-letter`.
- Job treo quá hạn (`locked_at` cũ) được requeue khi worker khởi động lại.
- Khi rỗng, loop ngủ tới `Notify` hoặc `KYUC_WORKER_IDLE_FALLBACK=10m`; không poll DB liên tục.

### 4.3 Upload presigned — trách nhiệm từng bên

1. **Browser**: tính SHA-256 (Web Crypto — cần secure context: HTTPS hoặc `http://localhost`), gọi presign, PUT trực tiếp bằng XHR để có progress, rồi gọi complete. Không gửi bytes qua `kyuc-api`.
2. **Gateway**: nhận presign/complete, gọi catalog, ký presigned PUT (TTL 10 phút, ký `Content-Type` để object không bị đổi loại) và presigned GET (TTL 15 phút) bằng credentials Backblaze B2 đọc từ Secret. Kiểm tra object tồn tại (`StatObject`) trước khi complete.
3. **Catalog**: quyết định provider (Storage Router), dedupe theo `sha256 UNIQUE`, cấp object key bất biến, ghi outbox. Không giữ credentials storage — chỉ giữ tên provider, bucket, quota (`KYUC_B2_QUOTA_BYTES`).
4. **Worker**: tải object về theo stream, tính lại SHA-256 (sai → asset `failed`, job `dead`), đọc EXIF (`DateTimeOriginal`, `OffsetTimeOriginal`, camera, GPS, width/height; parser JPEG APP1/TIFF riêng, không cần CGO), PATCH kết quả; job lỗi được retry, asset `failed` có thể re-presign để reset `pending`.
5. **Storage Router**: cấu hình chỉ provider `b2` (`KYUC_STORAGE_PROVIDERS=b2`), dùng provider khi `used_bytes < soft_cap × quota_bytes`; nếu vượt cap vẫn dùng provider cuối để không chặn upload (alert 90% đã báo trước). `used_bytes` lấy từ `asset_locations` theo provider, cập nhật khi complete/verify. Code router vẫn hỗ trợ nhiều provider nếu sau này thêm, nhưng không bật R2.

**CORS bắt buộc** trên bucket Backblaze B2: cho phép origin của FE (domain Vercel production, preview domain nếu upload trên preview, `http://localhost:5173` khi dev), method `PUT,GET,HEAD`, header `Content-Type`, expose `ETag` (xem [runbook](runbook.md#3-bucket-backblaze-b2--cors)).

**Vì sao không proxy upload qua pod?** Proxy tốn RAM/CPU pod, băng thông vào cluster, dễ timeout, và làm tăng egress của Neon nếu lưu bytes vào DB. Đánh đổi: cần cấu hình CORS đúng và chấp nhận browser phải tính hash trước khi upload (đọc file 1 lần, tốn vài trăm ms cho ảnh 10–25 MB).

## 5. Neon Free và scale-to-zero

Neon Free tự scale-to-zero compute sau ~5 phút không có kết nối/query. Thiết kế để không đánh thức DB khi idle:

| Cơ chế | Chi tiết |
| --- | --- |
| Pool nhỏ | `pgxpool` `MaxConns` clamp 1..5 (`KYUC_DB_MAX_CONNS` K8s: gateway 4, catalog 4, worker 2, search-backup 1); `MinConns=0`; `MaxConnIdleTime=60s`; `MaxConnLifetime=30m` |
| Không query nền | Không job định kỳ kiểu cron trong app; outbox dispatcher và worker loop ngủ tới khi có `Notify` hoặc hết `idle_fallback` 10 phút (> 5 phút scale-to-zero). Khi rỗng, 4 service không mở transaction nào |
| Không ping DB định kỳ | `/readyz` đọc trạng thái cache atomic (`db.Health`), chỉ ping khi chưa từng ready hoặc sau lỗi transient; không có background ping loop. `/healthz` luôn 200 để không bị restart oan khi Neon đang khởi động |
| Metrics không query khi scrape | Gauge `kyuc_storage_used_bytes`, `kyuc_storage_quota_bytes`, `kyuc_outbox_pending`, `kyuc_jobs{status}` được cập nhật sau mutation/claim; scrape `/metrics` không chạm DB |
| Chịu cold start | Lỗi transient của Neon (`57P03`, connection refused/timeout, `08xxx`, `53300`) được `db.IsTransient` nhận diện → trả 503 `database is warming up; retry shortly` thay vì 500; HTTP client retry + backoff; worker đẩy job về `queued` với backoff; migration Job có backoffLimit + retry của ArgoCD |
| Kết nối bị đóng khi scale-to-zero | pgxpool tự tạo lại connection; `Health` chuyển not-ready tạm thời rồi tự phục hồi sau khi query thành công |

**Đo thực tế local** (Postgres cùng máy, 4 service idle > 60s): `pg_stat_activity` của app về **0** kết nối; RSS idle: api 23.4 MiB, catalog 21.0 MiB, worker 23.5 MiB, search-backup 16.7 MiB — tổng **84.7 MiB** (xem [m1-verification.md](m1-verification.md)). Đánh đổi: sau thời gian idle, request đầu tiên có thể chậm 0.5–2s do Neon cold start; UI hiển thị lỗi thân thiện và người dùng bấm lại, hoặc `kyuc_db_connect_duration_seconds` trên dashboard cho biết độ trễ này.

## 6. Storage: Backblaze B2, quota, backup

- **Provider interface** (`internal/platform/storage`): `PresignPut`, `PresignGet`, `Stat`, `Get` (stream), dùng `minio-go` cho Backblaze B2 (S3-compatible, `path-style` bật); code vẫn hỗ trợ provider S3 khác nếu thêm sau này nhưng cấu hình hiện tại chỉ bật `b2`.
- **Object key**: `originals/sha256/aa/bb/<sha256>.<ext>` — bất biến, cùng nội dung luôn cùng key; không ghi đè object khác. Dedupe ở catalog trả `upload_required=false` kèm asset id khi sha256 đã `ready/verified`.
- **Vì sao chỉ Backblaze B2?** B2 Free 10 GB, egress miễn phí qua Cloudflare Bandwidth Alliance; một provider đơn giản, đủ cho ảnh cá nhân, không cần cấu hình R2. Alert hạn mức 80%/90% dựa trên quota cấu hình.
- **Hạn mức cấu hình**: `KYUC_B2_QUOTA_BYTES` mặc định 10 GiB (đặt thấp hơn hạn mức thật một chút để có vùng đệm). Alert tính theo quota cấu hình này.
- **Backup (M5)**: `search-backup` sẽ dump catalog (schema `catalog` + `gateway`?) theo ngày, ghi object vào prefix/bucket backup riêng trên B2, ghi `backup_runs`, kiểm tra khôi phục định kỳ vào schema tạm, metric `kyuc_backup_runs_total` / `kyuc_backup_last_success_timestamp_seconds`. Ảnh gốc đã nằm ở B2 nên không cần copy ảnh mỗi ngày; M5 có thể mirror object sang provider khác nếu cần.
- **Thumbnail (M2)**: worker sinh thumbnail WebP/JPEG (biến thể `thumb`) cùng bucket, lưu `asset_locations(variant='thumb')`; trang ngày dùng `ThumbURL` để giảm băng thông.

## 7. Frontend: React SPA trên Vercel

**Giao diện duy nhất — React + TypeScript + Ant Design trên Vercel** ([docs/frontend.md](frontend.md), [ADR 0010](adr/0010-react-antd-vercel.md)):

- `frontend/` dùng React 19, TypeScript 6, Vite 8, Ant Design 6 (`viVN`), pnpm 12.29.0; build tĩnh ra `dist/`. Không có Node runtime trong cluster; Vercel CDN phục vụ HTML/JS/CSS.
- Màn hình: đăng nhập/đăng xuất, trang ngày (DatePicker, thống kê, thẻ kỷ niệm, preview ảnh presigned, EXIF, badge verified), modal thêm kỷ niệm với upload nhiều ảnh có progress/retry.
- API same-origin `/api/*` qua `frontend/vercel.json` rewrite sang gateway; cookie `HttpOnly` + `SameSite=Lax` first-party, CORS gateway tắt mặc định. Nếu đặt `KYUC_FRONTEND_ORIGINS` (direct API mode), gateway bật CORS có credentials và cookie chuyển `SameSite=None` (cần HTTPS).
- Upload ảnh: Web Crypto SHA-256 → presign → XHR PUT trực tiếp lên Backblaze B2 → complete → tạo memory; không qua Vercel hay tunnel.
- `vercel.json`: SPA fallback `/(.*)` → `/index.html`, `Cache-Control: no-store` cho `/api/*`, header `X-Content-Type-Options`, `Referrer-Policy`, `X-Frame-Options`.
- CI có job `frontend` (`pnpm install --frozen-lockfile && pnpm build`); deploy FE do Vercel tự build từ Git, độc lập pipeline image Go/ArgoCD.
- Đánh đổi: 2 nơi deploy (Vercel + k3s), phụ thuộc Vercel, bundle ~1.03 MB JS (~332 KB gzip), bucket CORS phải thêm origin Vercel, rewrite `/api` cần kiểm chứng cookie thật trên trình duyệt; nếu Cloudflare Access bật cho gateway phải bypass `/api/*` cho rewrite.

**Go SSR cũ đã bỏ** ([ADR 0008](adr/0008-frontend-ssr-embedded.md) → [ADR 0011](adr/0011-remove-go-ssr.md)):

- Đã xoá `web/` (template, static, PWA, `embed.go`) và `internal/gateway/handlers_pages.go`; gateway chỉ còn API JSON + `/healthz`, `/readyz`, `/metrics`, `GET /` redirect 302 sang `KYUC_FRONTEND_URL`.
- Không còn HTML/static/PWA trong binary Go; PWA/manifest cho React FE là hạng mục M2.
- Gateway vẫn có security headers chung (`httpx.SecurityHeaders`); không còn CSP động vì không render HTML.
- Đánh đổi: không còn fallback UI khi Vercel gặp sự cố; nếu cần có thể nhúng static React vào image Go hoặc thêm lại trang fallback tối thiểu.

## 8. Auth

- Một người dùng (self-hosted); `createuser` tạo user với email + Argon2id (`m=19 MiB, t=2, p=1`, salt 16B, key 32B).
- Session: token 32 byte ngẫu nhiên, DB chỉ lưu SHA-256(token); cookie `HttpOnly`, `SameSite=Lax` (tự chuyển `SameSite=None` khi có `KYUC_FRONTEND_ORIGINS`; `none` bắt buộc `KYUC_COOKIE_SECURE=true`), `Secure` khi HTTPS, TTL 30 ngày (`KYUC_SESSION_TTL=720h`); logout revoke session. API cũng nhận `Authorization: Bearer <token>`.
- Login rate limit in-memory theo IP (10 lần / 5 phút, `limiter.go`), trả 429.
- Không lưu mật khẩu/plaintext token trong log; log chỉ có `user_id`, `request_id`, `trace_id`.

## 9. Ngân sách RAM

### 9.1 Theo thành phần (Kubernetes)

| Thành phần | Container | Request CPU/RAM | Limit CPU/RAM | Ghi chú |
| --- | --- | --- | --- | --- |
| k3s | server + agent + system pods | — | — | Traefik, CoreDNS, local-path, metrics-server, ServiceLB, containerd/kubelet |
| ArgoCD | application-controller | 50m / 192 MiB | 300m / 320 MiB | Deployment (3.x) |
| ArgoCD | repo-server | 50m / 128 MiB | 300m / 224 MiB | render Kustomize |
| ArgoCD | server | 20m / 64 MiB | 200m / 128 MiB | UI/API |
| ArgoCD | redis | 20m / 32 MiB | 100m / 64 MiB | cache |
| ArgoCD | dex-server | 10m / 32 MiB | 100m / 64 MiB | giữ lại cho SSO sau này |
| ArgoCD | notifications, applicationset | 0 | 0 | scale 0 |
| Ứng dụng | kyuc-api | 50m / 64 MiB | 500m / 256 MiB | |
| Ứng dụng | kyuc-catalog | 50m / 48 MiB | 500m / 192 MiB | |
| Ứng dụng | kyuc-worker | 50m / 64 MiB | 500m / 256 MiB | |
| Ứng dụng | kyuc-search-backup | 20m / 32 MiB | 200m / 128 MiB | |
| Ứng dụng | 4 migration Job | 20m / 32 MiB | 200m / 128 MiB | chỉ chạy lúc sync, PreSync hook, tự xoá sau TTL |
| Observability | VictoriaMetrics | 100m / 96 MiB | 500m / 256 MiB | single-node |
| Observability | VictoriaLogs | 50m / 64 MiB | 300m / 192 MiB | |
| Observability | Grafana Alloy | 50m / 64 MiB | 300m / 160 MiB | DaemonSet 1 pod (1 node) |
| Observability | Grafana | 64m / 96 MiB | 400m / 256 MiB | |
| Observability | kube-state-metrics | 20m / 32 MiB | 100m / 96 MiB | |
| Host (ngoài cluster) | cloudflared | — | — | ~20–40 MiB RAM host, do bạn tự chạy; không tính vào ngân sách cluster |
| Ngoài cluster | Frontend React (Vercel CDN) | — | — | 0 MiB cluster; file tĩnh trên Vercel, build bằng Node/pnpm lúc CI/deploy |

Tổng request: ArgoCD **448 MiB**, ứng dụng **208 MiB**, observability **352 MiB** → **1008 MiB** (+ k3s ~650 MiB thực tế). Tổng limit: 800 + 832 + 960 = **2592 MiB**.

### 9.2 Dự kiến thực tế khi idle

| Nhóm | Dự kiến idle | Cơ sở |
| --- | ---: | --- |
| k3s + system pods | ~600–700 MiB | kinh nghiệm k3s single node ít pod (chưa đo trên máy 7.6 GB) |
| ArgoCD | ~450–550 MiB | controller 200–250, repo 130–160, server 70–90, redis 40–60, dex 30–40 |
| Ứng dụng | ~120–200 MiB | đo local 4 binary Go idle = **84.7 MiB**; thêm page cache/GC và load thực tế |
| Observability | ~450–600 MiB | VM ~120–180, VL ~90–130, Alloy ~80–120, Grafana ~140–180, KSM ~40–60 |
| cloudflared (host) | ~20–40 MiB | tunnel outbound, 0 pod; ngoài ngân sách cluster |
| Frontend React (Vercel) | 0 MiB cluster | CDN tĩnh; không tốn RAM cluster, không Node runtime trong cluster |
| **Tổng idle** | **~1.7–2.0 GiB** (+ ~30 MiB cloudflared host) | còn ~2 GiB cho OS, page cache, đỉnh upload/verify |
| **Đỉnh ngắn hạn** (verify ảnh 25 MB, Grafana load) | < 3.0 GiB | limit tổng 2.6 GiB + k3s |

**Cách kiểm chứng trên cluster** (chưa chạy tại thời điểm bàn giao):

```bash
kubectl top nodes
kubectl top pods -A --sort-by=memory | head -25
kubectl -n kyuc get pods
```

Nếu thiếu RAM: giảm limit Grafana/VM hoặc tắt KSM (dashboard Pod RAM mất), hoặc scale ArgoCD `dex-server` = 0 nếu không dùng SSO; không nên giảm limit 4 service dưới 2× RSS idle.

### 9.3 Vì sao chọn observability nhẹ

- **VictoriaMetrics single-node** thay Prometheus: 1 binary, không cần operator, RAM thấp hơn Prometheus (Prometheus + sidecar/alertmanager dễ vượt 500 MiB), scrape 15s cho 4 app + KSM + cAdvisor đủ.
- **VictoriaLogs** thay Loki: Loki cần nhiều thành phần (distributor/ingester/querier) hoặc single binary vẫn ~150–300 MiB + index; VictoriaLogs 1 binary ~64–128 MiB, nhận log qua Loki push API nên Alloy vẫn dùng `loki.write`.
- **Grafana Alloy** thay Promtail: Alloy còn sống, hỗ trợ discovery Kubernetes API (không cần mount `/var/log/pods`) và có thể mở rộng sang metrics/traces sau.
- **Grafana Alerting** thay vmalert + Alertmanager: bớt 1 pod (~30–50 MiB); đánh đổi: alert rules provisioning phức tạp hơn YAML Prometheus, contact point thêm trong UI.
- **Trace**: OTel SDK trong app, sampler 0.1, chỉ gửi OTLP nếu đặt `OTEL_EXPORTER_OTLP_ENDPOINT`; chưa chạy Tempo/Jaeger (tiết kiệm ~150–300 MiB). Khi chưa có backend, log vẫn mang `trace_id`/`span_id` để đối chiếu VictoriaLogs.
- Chi tiết: [ADR 0004](adr/0004-observability-stack.md), [docs/observability.md](observability.md).

## 10. Bảo mật ở mức M1

- Container chạy user `65532:65532`, `readOnlyRootFilesystem: true` (chỉ mount `/tmp` emptyDir nếu cần), `allowPrivilegeEscalation: false`, `capabilities.drop: ["ALL"]`, `seccompProfile: RuntimeDefault`.
- Mọi pod có `livenessProbe` + `readinessProbe`; Deployment có `resources.requests/limits`, `terminationGracePeriodSeconds`, `revisionHistoryLimit` hợp lý.
- Secret chỉ ở K8s Secret (`kyuc-gateway-db`, `kyuc-catalog-db`, `kyuc-media-db`, `kyuc-search-backup-db`, `kyuc-internal`, `kyuc-storage`, `grafana-admin`), không commit; script tạo secret đọc từ `.env` (hoặc `.env.secrets`) đã gitignore; `create-secrets.sh` từ chối placeholder `REPLACE_ME`/`change-me`.
- **Edge**: Cloudflare edge kết thúc TLS/DNS/WAF; `cloudflared` do người vận hành tự chạy trên host với token riêng (token không nằm trong repo/cluster); Ingress chỉ HTTP, route theo `Host` tới `kyuc-api` (API host), `grafana` (Grafana host) và `argocd-server` (ArgoCD host); catalog/worker/search-backup chỉ ClusterIP; `/internal/*` yêu cầu token. **Cloudflare Access bắt buộc cho Grafana/ArgoCD**; API host có thể bật Access nhưng phải bypass `/api/*` cho Vercel rewrite (hoặc dùng direct API mode) để FE không bị 302 về trang Access. ArgoCD chạy insecure HTTP sau Traefik (`ARGOCD_SERVER_INSECURE=true`) nên không được mở trực tiếp inbound port 80 ra Internet.
- **Frontend**: React SPA tĩnh trên Vercel, không chứa secret, không lưu token trong localStorage (chỉ cookie `HttpOnly`); gateway mặc định không bật CORS (`KYUC_FRONTEND_ORIGINS=""`). Khi bật direct API, CORS chỉ chấp nhận origin trong danh sách, preflight origin lạ trả 403, cookie `SameSite=None` chỉ cho phép nếu `KYUC_COOKIE_SECURE=true`. `vercel.json` đặt `X-Content-Type-Options`, `Referrer-Policy`, `X-Frame-Options`; CSP trên Vercel chưa cấu hình ở M1.
- Upload giới hạn 25 MiB (`KYUC_MAX_UPLOAD_BYTES`), MIME cho phép `image/jpeg`, `image/png`, `image/webp`; JSON body giới hạn kích thước; server có `ReadHeaderTimeout`, `ReadTimeout`, `WriteTimeout`, `IdleTimeout`.
- Không dùng `NetworkPolicy` ở M1 (k3s tắt network-policy controller để tiết kiệm RAM); khi cần hardening M2+, bật lại và thêm policy chặn traffic ngoài ingress → api, api → catalog, catalog/worker → Postgres ngoài cluster (egress).
- Rate limit login in-memory; WAF/DDoS ở Cloudflare edge; nên bật Cloudflare Access (email OTP/policy) hoặc rate limiting của Cloudflare cho domain public vì app chỉ có 1 user + mật khẩu.

## 11. Những gì M1 chưa làm (có chủ đích)

| Hạng mục | Milestone | Ghi chú |
| --- | --- | --- |
| Thumbnail, HEIC/HEIF, xoay theo EXIF, nhiều ảnh/memory | M2 | Schema đã có `variant`, `position`; worker là nơi thêm processor |
| Lọc/tìm theo người, địa điểm, thẻ; trang năm/tháng | M3 | Index `memories_year_month_idx`, bảng people/places/tags đã có |
| Backup tự động + kiểm tra restore + search service | M5 | `search_backup` schema + service placeholder đã dựng |
| Multi-user, chia sẻ, quyền riêng tư | ngoài M1 | Schema `users` đã tách được; session theo user |
| Trace backend (Tempo/Jaeger) | khi cần | OTel exporter đã sẵn, chỉ cần đặt env + thêm pod |
| Bảo vệ ArgoCD/Grafana bằng Cloudflare Access khi expose | M1 (ingress sẵn) | Ingress + hostname đã có; **phải tạo Access policy** trên Cloudflare trước khi dùng; xem [cloudflare-tunnel.md](cloudflare-tunnel.md) mục 5 |
| Bỏ Cloudflare Access / chỉ port-forward ArgoCD/Grafana | M2+ (tuỳ chọn) | Xoá ingress tương ứng hoặc không tạo public hostname; khi đó dùng port-forward HTTP (`8080:80` cho ArgoCD) |
| PWA/manifest cho React FE, Playwright E2E browser | M2 | PWA cũ đã bỏ cùng Go SSR; FE chưa có test browser tự động |
| Cloudflared chạy trong cluster (GitOps hoá token) hoặc HA tunnel | M2+ (nếu cần) | Hiện chạy trên host như mô hình PTIT; [ADR 0009](adr/0009-cloudflare-tunnel.md) |
| Multi-arch image, mTLS, NetworkPolicy, Sealed Secrets | M2+ | [ADR 0005](adr/0005-kustomize-vs-helm.md), [ADR 0007](adr/0007-secrets.md) |
