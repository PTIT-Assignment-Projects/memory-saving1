# Observability

Bộ stack chạy trong namespace `observability`, quản lý bởi Application `kyuc-observability` (ArgoCD app-of-apps). Tất cả image pin phiên bản, manifest viết tay (không Helm/operator) để kiểm soát RAM.

## 1. Thành phần

| Thành phần | Image | Service / cổng | PVC | Request / Limit | Vai trò |
| --- | --- | --- | --- | --- | --- |
| VictoriaMetrics | `victoriametrics/victoria-metrics:v1.159.0` | `victoriametrics:8428` | `victoriametrics-data` 5Gi | 100m/96Mi → 500m/256Mi | TSDB + scrape (`/metrics` app, KSM, cAdvisor qua K8s SD) |
| VictoriaLogs | `victoriametrics/victoria-logs:v1.57.0` | `victorialogs:9428` | `victorialogs-data` 5Gi | 50m/64Mi → 300m/192Mi | Lưu log, nhận Loki push API |
| Grafana Alloy | `grafana/alloy:v1.23.0` | `alloy:12345` | — | 50m/64Mi → 300m/160Mi | Thu log pod (Kubernetes API) → VictoriaLogs |
| Grafana | `grafana/grafana:13.4.1` + plugin `victoriametrics-logs-datasource@0.36.1` | `grafana:3000` | `grafana-data` 1Gi | 64m/96Mi → 400m/256Mi | Datasource, dashboard, alerting |
| kube-state-metrics | `registry.k8s.io/kube-state-metrics/kube-state-metrics:v2.21.0` | `kube-state-metrics:8080` | — | 20m/32Mi → 100m/96Mi | Metrics trạng thái K8s (restart, OOM, deployment, job) |

Tổng: request **352 MiB**, limit **960 MiB** (CPU request 284m / limit 1600m). Dự kiến idle 450–600 MiB. PVC 5+5+1 = 11 GiB trên local-path (`/var/lib/rancher/k3s/storage`); thư mục PVC của local-path tạo với quyền 0777 nên container non-root ghi được (fsGroup không có tác dụng với hostPath/local-path, không cần thiết).

Tất cả pod có `securityContext` non-root, `readOnlyRootFilesystem` (trừ volume ghi), drop ALL, probes; PVC dùng `ReadWriteOnce` + `strategy: Recreate` cho các workload 1 replica gắn PVC.

## 2. Truy cập

Grafana có public hostname **`https://memory-saving-test1-grafana.vucongtuanduong.dpdns.org`** (Cloudflare Tunnel → Traefik Ingress `deploy/k8s/observability/grafana/ingress.yaml` → `grafana:3000`; `GF_SERVER_ROOT_URL`/`GF_SERVER_DOMAIN` đặt theo hostname). **Bắt buộc bật Cloudflare Access** cho hostname này trước khi dùng; xem [cloudflare-tunnel.md](cloudflare-tunnel.md).

```bash
# Grafana — public (qua Cloudflare Access)
# https://memory-saving-test1-grafana.vucongtuanduong.dpdns.org — user admin, password:
kubectl -n observability get secret grafana-admin -o jsonpath='{.data.password}' | base64 -d; echo

# Grafana — port-forward dự phòng (nội bộ)
kubectl -n observability port-forward svc/grafana 3000:3000
# http://localhost:3000

# VictoriaMetrics UI (vmui) — xem target scrape
kubectl -n observability port-forward svc/victoriametrics 8428:8428
# http://localhost:8428/targets  và  http://localhost:8428/vmui

# VictoriaLogs UI
kubectl -n observability port-forward svc/victorialogs 9428:9428
# http://localhost:9428/select/vmui

# Alloy UI (trạng thái pipeline)
kubectl -n observability port-forward deploy/alloy 12345:12345
# http://localhost:12345
```

Grafana datasource được provision sẵn (`configmap-datasources.yaml`):

| Datasource | UID | Type | URL |
| --- | --- | --- | --- |
| VictoriaMetrics | `victoriametrics` (default) | `prometheus` | `http://victoriametrics.observability.svc.cluster.local:8428` |
| VictoriaLogs | `victorialogs` | `victoriametrics-logs-datasource` | `http://victorialogs.observability.svc.cluster.local:9428` |

Dashboard JSON dùng UID `victoriametrics` cố định; nếu đổi UID phải sửa cả `configmap-dashboard.yaml`.

## 3. Metrics

### 3.1 Nguồn scrape (VictoriaMetrics `scrape.yml`)

| Job | Target | Ghi chú |
| --- | --- | --- |
| `kyuc-apps` | `kyuc-api.kyuc.svc.cluster.local:8080`, `kyuc-catalog...:8080`, `kyuc-worker...:8080`, `kyuc-search-backup...:8080` | `/metrics`, label `cluster: local` |
| `kube-state-metrics` | `kube-state-metrics.observability.svc.cluster.local:8080` | |
| `cadvisor` | Kubernetes node SD (`role: node`), `/metrics/cadvisor`, bearer token service account | Pod RAM/CPU/restart container metrics; relabel `instance` = node name |

RBAC: `victoriametrics` ServiceAccount có quyền đọc nodes/services/endpoints/pods (xem `rbac.yaml`).

### 3.2 Metric do app expose

| Metric | Type | Labels | Ý nghĩa |
| --- | --- | --- | --- |
| `kyuc_http_server_requests_total` | counter | `service`, `method`, `route`, `status` | Số request HTTP |
| `kyuc_http_server_request_duration_seconds` | histogram | `service`, `method`, `route` | Độ trễ HTTP |
| `kyuc_db_connect_duration_seconds` | histogram | `service`, `result` | Thời gian kết nối + ping DB — đo Neon cold start |
| `kyuc_db_pings_total` | counter | `service`, `result` | Số lần ping DB (chỉ khi chưa ready hoặc vừa lỗi transient) |
| `kyuc_upload_presign_total` | counter | `result`, `provider` | Presign (`ok`, `existing`, `error`) |
| `kyuc_upload_complete_total` | counter | `result` | Complete (`ok`, `already`, `not_found`, `error`) |
| `kyuc_storage_used_bytes` | gauge | `provider` | Dung lượng đã dùng (cập nhật sau mutation, không query lúc scrape) |
| `kyuc_storage_quota_bytes` | gauge | `provider` | Quota cấu hình |
| `kyuc_outbox_pending` | gauge | — | Số event chưa publish |
| `kyuc_outbox_deliveries_total` | counter | `result` | Giao event sang worker (`ok`/`error`) |
| `kyuc_asset_completions_total` | counter | `result` | Asset complete |
| `kyuc_jobs` | gauge | `status` | Số job theo `queued/running/done/dead` |
| `kyuc_oldest_queued_seconds` | gauge | — | Tuổi job queued lâu nhất |
| `kyuc_job_duration_seconds` | histogram | `kind`, `result` | Thời gian xử lý job |
| `kyuc_jobs_processed_total` | counter | `kind`, `result` | Số job đã xử lý |
| `kyuc_backup_runs_total`, `kyuc_backup_last_success_timestamp_seconds` | counter/gauge | `status` | **M5** — hiện chưa có, rule `backup-failed` dùng `noDataState: OK` |

Metric Go runtime/process mặc định của `client_golang` (`go_goroutines`, `process_resident_memory_bytes`, ...) cũng có.

### 3.3 Dashboard `Ký Ức — Overview` (12 panel)

| Panel | Query chính |
| --- | --- |
| HTTP request rate | `sum by (service, route) (rate(kyuc_http_server_requests_total[5m]))` |
| HTTP p95 latency | `histogram_quantile(0.95, sum by (le, service, route) (rate(kyuc_http_server_request_duration_seconds_bucket[5m])))` |
| HTTP 5xx ratio | `sum(rate(...{status=~"5.."}[5m])) / clamp_min(sum(rate(...[5m])), 1e-9)` |
| Job queue depth | `kyuc_jobs` (theo status) |
| Job processing p95 | `histogram_quantile(0.95, sum by (le, kind) (rate(kyuc_job_duration_seconds_bucket[5m])))` |
| Storage used vs quota | `kyuc_storage_used_bytes`, `kyuc_storage_quota_bytes` |
| Pod RAM (working set) | `sum by (pod) (container_memory_working_set_bytes{namespace="kyuc", container!="", container!="POD"})` |
| Pod restarts (15m) | `increase(kube_pod_container_status_restarts_total{namespace="kyuc"}[15m])` |
| Neon cold start — DB connect | `histogram_quantile(0.95, sum by (le, service) (rate(kyuc_db_connect_duration_seconds_bucket[15m])))` + lỗi |
| Outbox pending | `kyuc_outbox_pending` |
| Uploads completed (1h) | `increase(kyuc_upload_complete_total{result="ok"}[1h])` |
| Job dead-letter | `sum(kyuc_jobs{status="dead"})` |

## 4. Alert rules (Grafana Alerting, provisioned)

Folder `Ký Ức`, group `kyuc`, interval 1m, datasource `victoriametrics`. Contact point **chưa có** trong repo (không chứa secret) — thêm trong Grafana UI, xem mục 7.

| UID | Tên | Điều kiện | For | Severity | NoData |
| --- | --- | --- | --- | --- | --- |
| `kyuc-pod-restarts` | Pod OOM / restart | `increase(kube_pod_container_status_restarts_total{namespace="kyuc"}[10m]) > 0` OR `kube_pod_container_status_last_terminated_reason{namespace="kyuc",reason="OOMKilled"} == 1` | 0s | warning | OK |
| `kyuc-job-dead` | Media job dead-letter | `sum(kyuc_jobs{status="dead"}) > 0` | 0s | critical | OK |
| `kyuc-storage-80` | Storage đạt 80% hạn mức | `max by (provider) (kyuc_storage_used_bytes / kyuc_storage_quota_bytes) > 0.8` | 5m | warning | OK |
| `kyuc-storage-90` | Storage đạt 90% hạn mức | như trên `> 0.9` | 0s | critical | OK |
| `kyuc-backup-failed` | Backup catalog thất bại | `increase(kyuc_backup_runs_total{status="failed"}[24h]) > 0` OR `(time() - kyuc_backup_last_success_timestamp_seconds) > 129600` | 0s | critical | OK (M5 mới có dữ liệu) |

Mỗi rule có `annotations.summary` + `description` tiếng Việt kèm lệnh/việc cần làm. `execErrState: Error` để lỗi truy vấn không bị che.

## 5. Logs

### 5.1 Pipeline

```text
app (slog JSON → stdout)
  → container runtime (/var/log/pods trên node)
  → Alloy: discovery.kubernetes (role=pod, namespaces kyuc + observability)
           → loki.source.kubernetes (đọc qua Kubernetes API, không cần hostPath)
           → loki.write → http://victorialogs.observability.svc.cluster.local:9428/insert/loki/api/v1/push?_stream_fields=namespace,pod,container,component
  → VictoriaLogs (PVC 5Gi)
```

- Alloy dùng ServiceAccount `alloy` với RBAC đọc pods/log (xem `rbac.yaml`).
- Stream fields: `namespace`, `pod`, `container`, `component` (lấy từ label `app.kubernetes.io/component`).
- Log app là JSON một dòng: `time`, `level`, `msg`, `service`, `version`, `trace_id`, `span_id` (khi có trace context), thêm field tùy ngữ cảnh (`request_id`, `method`, `path`, `status`, `duration_ms`, `asset_id`, `job_id`, `error`, ...). Không log mật khẩu, token, cookie, DSN.

### 5.2 LogsQL mẫu (Grafana → Explore → VictoriaLogs, hoặc UI VictoriaLogs)

```logsql
# Tất cả log lỗi của namespace kyuc trong 1 giờ
_time:1h namespace:kyuc level:ERROR

# Log của worker
_time:1h namespace:kyuc pod:~"kyuc-worker.*"

# Theo trace_id (lấy từ response header hoặc log)
_time:24h trace_id:"<trace_id>"

# Lỗi upload/verify
_time:24h namespace:kyuc msg:~"(verify|upload|presign)" level:(ERROR|WARN)

# Log migration Job
_time:24h namespace:kyuc component:~"migrate-.*"
```

VictoriaLogs UI: `http://localhost:9428/select/vmui` (port-forward) — nhập LogsQL trực tiếp.

## 6. Traces

- OTel SDK trong cả 4 service (`internal/platform/telemetry`), sampler tỉ lệ `KYUC_TRACE_SAMPLE_RATIO` (mặc định 0.1), propagation W3C `traceparent` giữa api → catalog → worker. Span hiện có: HTTP server (`kyuc/httpserver`) và HTTP client nội bộ (`kyuc/httpclient`, tự inject `traceparent`); query DB chưa được instrument thành span riêng nhưng log vẫn mang `trace_id` nhờ context.
- **Chưa có backend trace** (không chạy Tempo/Jaeger) để tiết kiệm 150–300 MiB. Khi `OTEL_EXPORTER_OTLP_ENDPOINT` rỗng, exporter không gửi đi đâu nhưng `trace_id`/`span_id` vẫn được đưa vào log (mọi log line trong span có `trace_id`) → tra log theo trace_id trong VictoriaLogs.
- Muốn bật trace backend: thêm Deployment Tempo (hoặc Jaeger) + đặt `OTEL_EXPORTER_OTLP_ENDPOINT=http://tempo:4318` trong ConfigMap; không cần sửa code.

## 7. Thêm contact point / notification (làm 1 lần sau khi cài)

1. Mở Grafana (port-forward ở mục 2) → **Alerting → Contact points → Add contact point**.
   - Webhook: dán URL (ví dụ Slack incoming webhook, Discord webhook, ntfy).
   - Email: cấu hình SMTP trong `grafana.ini` (chưa cấu hình ở M1).
2. **Alerting → Notification policies** → route folder `Ký Ức` (hoặc default) tới contact point vừa tạo.
3. Kiểm tra: **Alerting → Alert rules** → bấm nút evaluate/test (hoặc `Contact points → Test`) để gửi thử.
4. State contact point được lưu trong PVC `grafana-data` (1Gi) nên tồn tại khi pod restart; nếu xoá PVC thì tạo lại.
5. Muốn khai báo bằng code (GitOps): thêm contact point vào `configmap-alerting.yaml` dưới `contactPoints` + `policies` (nhớ không nhúng secret thật; Grafana provisioning hỗ trợ biến môi trường `$VAR`).

## 8. Kiểm tra sau khi cài

Chạy lần lượt sau khi `kyuc-observability` Synced:

```bash
kubectl -n observability get pods,pvc,svc,ingress
kubectl -n observability logs deploy/victoriametrics --tail=50
kubectl -n observability logs deploy/alloy --tail=50
kubectl -n observability logs deploy/grafana --tail=80 | grep -iE 'plugin|provision|error' || true
curl -sSI https://memory-saving-test1-grafana.vucongtuanduong.dpdns.org/ | head -5   # 302 Access nếu đã bật Access
```

Checklist:

- [ ] **VM targets**: port-forward `svc/victoriametrics 8428:8428`, mở `/targets` → `kyuc-apps` 4/4 UP, `kube-state-metrics` UP, `cadvisor` UP. Nếu `kyuc-apps` down: kiểm tra Service/port và DNS từ pod VM (`kubectl -n observability exec deploy/victoriametrics -- wget -qO- http://kyuc-api.kyuc.svc.cluster.local:8080/metrics | head`).
- [ ] **Grafana Ingress + Access**: `kubectl -n observability get ingress grafana` có host `memory-saving-test1-grafana.vucongtuanduong.dpdns.org`; Cloudflare Tunnel public hostname trỏ `http://127.0.0.1:80`; Cloudflare Access policy đã bật; mở hostname trên browser thấy trang Access → Grafana login.
- [ ] **Grafana datasource**: Configuration → Data sources → VictoriaMetrics → Save & test; VictoriaLogs → Save & test. Nếu plugin chưa load: kiểm tra `kubectl -n observability logs deploy/grafana | grep -i plugin` (cần internet để tải plugin lúc khởi động; `GF_PLUGINS_PREINSTALL_SYNC=true` sẽ retry).
- [ ] **Dashboard**: Dashboards → `Ký Ức — Overview` có 12 panel, panel HTTP/Job/Outbox có dữ liệu sau khi upload thử 1 ảnh; panel Pod RAM có dữ liệu từ cAdvisor (cần 1–2 phút).
- [ ] **Logs**: Explore → VictoriaLogs → query `namespace:kyuc` → thấy log JSON của 4 service; thử query theo `trace_id` của một request (log middleware có trace_id).
- [ ] **Alert rules**: Alerting → Alert rules → folder `Ký Ức` có 5 rule, state Normal (chưa có contact point thì chỉ hiện trong UI). Thử upload ảnh có sha sai/verify fail để thấy `kyuc-job-dead` firing (hoặc tạm sửa ngưỡng storage).
- [ ] **PVC**: `kubectl -n observability get pvc` → 3 PVC Bound (`victoriametrics-data`, `victorialogs-data`, `grafana-data`).
- [ ] **RAM**: `kubectl top pods -n observability` → tổng idle kỳ vọng 450–600 MiB, không pod nào sát limit (OOM).
- [ ] **Restart**: `kubectl -n observability rollout restart deploy/grafana` → sau restart contact point/dashboard vẫn còn; log vẫn tiếp tục vào VL (VM/VL giữ PVC).

Nếu cần debug Alloy: mở UI `:12345` (port-forward) xem component health; log Alloy báo lỗi RBAC (`pods/log` forbidden) → kiểm tra `rbac.yaml` được apply (nằm trong kustomization observability).

## 9. Giới hạn & lưu ý

- **Chưa kiểm chứng runtime trên cluster 7.6 GB** tại thời điểm bàn giao: manifest đã qua `kubectl kustomize` + `kubeconform -strict`, YAML/JSON/alerting parse hợp lệ, nhưng chưa thấy Alloy/VL/VM/Grafana chạy thật. Checklist mục 8 là các bước xác nhận bắt buộc khi dựng cluster.
- **Grafana ingress** (`deploy/k8s/observability/grafana/ingress.yaml`) đi qua Cloudflare Tunnel → Traefik HTTP; **bắt buộc Cloudflare Access**. Không mở trực tiếp port 80/3000 ra Internet. ArgoCD cũng có ingress + Access riêng (`docs/cloudflare-tunnel.md`).
- **Retention chưa đặt**: VM giữ mặc định (không giới hạn rõ ràng, phụ thuộc dung lượng PVC 5Gi); VictoriaLogs giữ tới khi đầy đĩa. Nên theo dõi dung lượng `/var/lib/rancher/k3s/storage` và thêm cờ retention ở M2:
  - VM: `-retentionPeriod=30d` (hoặc `-retention.maxDiskSpaceUsageBytes=4GiB`)
  - VL: `-retentionPeriod=14d` (cờ tuỳ phiên bản; kiểm tra `victoria-logs -help` với image đang pin)
- **Không có alert cho dung lượng đĩa/PVC** (chỉ alert pod restart/OOM, job dead, storage B2, backup). M2 nên thêm rule PVC usage.
- **Log pod bị xoá khi pod bị xoá khỏi API**: Alloy đọc log qua Kubernetes API; pod đã bị xoá hẳn thì log cũ chỉ còn trong VictoriaLogs (đã đẩy), không có trong `kubectl logs`; ngược lại nếu Alloy down lâu, log của pod đã xoá có thể mất — chấp nhận ở M1.
- **Alert `backup-failed`** không có dữ liệu cho tới M5; `noDataState: OK` tránh báo động giả.
- **Grafana plugin** tải từ internet lúc khởi động (`GF_PLUGINS_PREINSTALL`); cluster offline sẽ không có datasource logs (metrics/dashboard vẫn chạy). Có thể bake plugin vào image riêng nếu cần offline.
- **Không có HA**: mỗi thành phần 1 replica, PVC local-path. Mất node = mất observability (không mất dữ liệu nghiệp vụ ở Neon/B2).
