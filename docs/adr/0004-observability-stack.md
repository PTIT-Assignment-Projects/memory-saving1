# ADR 0004 — Observability nhẹ: VictoriaMetrics + VictoriaLogs + Alloy + Grafana + KSM

- **Trạng thái**: Chấp nhận (M1)
- **Ngày**: 2026-12-31

## Bối cảnh

Cần metrics, log, dashboard và alert cho 4 service + cluster trên máy 7.6 GB RAM, tổng ngân sách observability nên ≤ 600 MiB thực tế (request 352 MiB, limit 960 MiB). Yêu cầu thực tế: biết pod nào restart/OOM, job nào dead, storage đạt 80/90%, backup thất bại (M5), độ trễ HTTP/DB, log có `trace_id` để đối chiếu. Không cần HA, multi-tenant, log retention dài.

## Quyết định

| Thành phần | Vai trò | Image pin | Request / Limit |
| --- | --- | --- | --- |
| **VictoriaMetrics** single-node | TSDB + scraper (`/metrics` 4 app, KSM, cAdvisor qua K8s SD) | `victoriametrics/victoria-metrics:v1.159.0` | 96 / 256 MiB |
| **VictoriaLogs** | Lưu log, nhận Loki push API | `victoriametrics/victoria-logs:v1.57.0` | 64 / 192 MiB |
| **Grafana Alloy** | Đọc log pod qua Kubernetes API (discovery.kubernetes role=pod, namespace kyuc + observability), đẩy `loki.write` → VictoriaLogs | `grafana/alloy:v1.23.0` | 64 / 160 MiB |
| **Grafana** | Dashboard + Alerting (provisioned datasources, dashboards, alert rules) | `grafana/grafana:13.4.1` + plugin `victoriametrics-logs-datasource@0.36.1` | 96 / 256 MiB |
| **kube-state-metrics** | Metrics trạng thái K8s (restart, OOM, deployment, job) | `registry.k8s.io/kube-state-metrics/kube-state-metrics:v2.21.0` | 32 / 96 MiB |

- **Metrics**: app expose `/metrics` bằng `prometheus/client_golang`; tên metric tiền tố `kyuc_` (HTTP request/duration, DB connect duration, outbox pending/deliveries, jobs theo status, oldest queued, job duration, storage used/quota, upload complete, backup M5). VM scrape 15s, static targets cho 4 service + KSM, cAdvisor qua `kubernetes_sd_configs role=node` với bearer token service account.
- **Logs**: app ghi JSON ra stdout (slog) gồm `time, level, msg, service, trace_id, span_id, ...`; Alloy thu qua Kubernetes API (không cần hostPath `/var/log/pods`) và ghi vào VictoriaLogs với stream fields `namespace,pod,container,component`. Không dùng sidecar log shipper.
- **Traces**: OTel SDK trong app, sampler tỉ lệ 0.1 (`KYUC_TRACE_SAMPLE_RATIO`), chỉ export OTLP HTTP nếu đặt `OTEL_EXPORTER_OTLP_ENDPOINT`; chưa chạy Tempo/Jaeger. Log vẫn mang `trace_id`/`span_id` (khi không có OTLP endpoint) để tra cứu trong VictoriaLogs.
- **Alerting**: dùng **Grafana Alerting** provisioned (`configmap-alerting.yaml`, 5 rule: pod restart/OOM, media job dead, storage >80%, storage >90%, backup failed). Contact point (webhook/Telegram/email) thêm trong Grafana UI vì repo không chứa secret; rule `backup-failed` có `noDataState: OK` để không báo động giả trước M5.
- **Storage**: PVC 5 GiB cho VM, 5 GiB cho VictoriaLogs (local-path); chưa cấu hình retention chi tiết — VM giữ mặc định, VictoriaLogs giữ tới khi đầy đĩa (cần theo dõi; M2 có thể thêm `-retentionPeriod`/`-retention.maxDiskSpaceUsageBytes`).

## Phương án thay thế

| Thành phần | Phương án khác | RAM/độ phức tạp | Kết luận |
| --- | --- | --- | --- |
| Metrics | Prometheus + Alertmanager | Prometheus ~250–500 MiB + AM ~50–100 MiB; cần cấu hình rule riêng | Loại vì RAM |
| Metrics | VictoriaMetrics operator + vmagent/vmalert | Thêm operator + CRD + pod | Loại; single-node + Grafana alerting đủ |
| Logs | Loki single binary + Promtail | Loki ~150–300 MiB; Promtail DaemonSet ~40–80 MiB | Loại vì RAM |
| Logs | VictoriaLogs + Alloy (chọn) | ~64–128 MiB + ~64–100 MiB; 1 binary logs, nhận Loki push | **Chọn** |
| Logs | Không lưu log, chỉ `kubectl logs` | 0 MiB | Loại: không tra được sau restart, không có alert theo log |
| Alerts | vmalert + Alertmanager | +1–2 pod 50–80 MiB | Loại ở M1; Grafana Alerting đã có sẵn |
| Traces | Tempo/Jaeger | +150–300 MiB + storage | Hoãn; M1 chỉ cần trace_id trong log |
| Collector | Promtail | ~40–80 MiB, cần hostPath | Loại; Alloy linh hoạt hơn, cùng RAM |

## Hệ quả

- **Tích cực**: tổng request 352 MiB, dự kiến idle 450–600 MiB (nằm trong ngân sách); mỗi thành phần 1 binary/deployment, không operator/CRD; alert + dashboard + log trong 1 UI Grafana; log có `trace_id` để đối chiếu request; PVC 2×5 GiB nhỏ.
- **Tiêu cực / đánh đổi**:
  - **Chưa kiểm chứng runtime trên cluster** tại thời điểm bàn giao: mới validate manifest (kustomize + kubeconform + YAML parse), chưa thấy Alloy đẩy log, VictoriaLogs nhận đúng query param `_stream_fields`, plugin Grafana load, alert rule evaluate. Cần kiểm tra theo checklist [observability.md](../observability.md#8-kiểm-tra-sau-khi-cài).
  - **Grafana Alerting provisioning** phức tạp hơn YAML Prometheus rule; contact point phải thêm thủ công; chưa có silences/notification policy tinh chỉnh.
  - **Không có trace backend**: khi cần xem span chi tiết phải bật OTLP endpoint + thêm Tempo (hoặc gửi tới dịch vụ ngoài) — code đã sẵn exporter, chỉ thêm env + pod.
  - **Retention chưa chốt**: VM/VL có thể đầy PVC 5 GiB nếu log nhiều; alert disk chưa có (chỉ alert pod restart/OOM). M2 nên thêm alert PVC usage + retention.
  - **cAdvisor scrape qua K8s API** có thể nặng hơn kubelet trực tiếp; với 1 node thì không đáng kể.
  - **VictoriaLogs single-node** không có replication; mất PVC = mất log (metrics cũng vậy). Chấp nhận vì observability là phụ trợ, dữ liệu nghiệp vụ nằm ở Neon/B2.
- **Khi nào xem lại**: cần debug phân tán sâu → thêm Tempo; log volume lớn → tăng PVC + retention + có thể chuyển Loki nếu cần ecosystem; cần alert routing phức tạp → vmalert/Alertmanager hoặc Grafana Cloud.
