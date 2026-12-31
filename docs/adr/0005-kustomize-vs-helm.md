# ADR 0005 — Kustomize cho app, không dùng Helm

- **Trạng thái**: Chấp nhận (M1)
- **Ngày**: 2026-12-31

## Bối cảnh

Cần đóng gói 4 Deployment + 4 Service + 4 migration Job + ConfigMap + Ingress + namespace cho Ký Ức và bộ observability, triển khai bằng ArgoCD. Repo tham khảo PTIT dùng Helm chart trong repo config riêng; ArgoCD hỗ trợ cả Helm và Kustomize. Ràng buộc: 1 người duy trì, 1 cluster, 1 môi trường (local), muốn đọc được manifest cuối cùng dễ dàng và CI kiểm tra được không cần cài Helm.

## Quyết định

- **App + observability**: Kustomize thuần (`deploy/k8s/base`, `deploy/k8s/overlays/local`, `deploy/k8s/observability`), overlay dùng `images` để CI bump `newName`/`newTag`, `namespace` để gán namespace. Không templating, không values.yaml.
- **ArgoCD**: cài bằng manifest pin `v3.6.7` qua `deploy/argocd/install.sh` (không dùng Helm chart của ArgoCD), sau đó `kubectl set resources`, scale notifications/applicationset = 0, apply `root.yaml`.
- **k3s**: tắt `helm-controller` (xem [runbook](../runbook.md#4-cài-k3s-single-node)) vì không có HelmChart CRD nào cần chạy; ArgoCD tự render Kustomize trong repo-server.
- Không có chart/operator riêng cho app; observability dùng manifest viết tay (VM, VL, Alloy, Grafana, KSM) thay vì Helm chart upstream để kiểm soát RAM limit chính xác và tránh CRD/operator.

## Phương án thay thế

| Phương án | Ưu | Nhược | Kết luận |
| --- | --- | --- | --- |
| Kustomize base + overlay (chọn) | Manifest là YAML thuần, `kubectl kustomize` kiểm tra trong CI không cần Helm; ArgoCD native; bump image = sửa 1 dòng; không thêm binary/CRD | Không có logic điều kiện/lặp; multi-env nhiều khác biệt phải viết overlay/patch thủ công; không có chart versioning | **Chọn** |
| Helm chart tự viết | Templating mạnh, values theo env, chart version | Thêm Helm binary trong CI/ArgoCD; manifest sinh ra khó đọc; 1 env thì lợi ích templating không đáng kể; dễ lạm dụng `if` phức tạp | Loại ở M1 |
| Helm chart cộng đồng (VictoriaMetrics, Grafana, ArgoCD) | Có sẵn nhiều cấu hình, nâng cấp nhanh | Kéo theo CRD/operator/subchart (kube-state-metrics, prometheus-node-exporter, default rules) → RAM vượt ngân sách, khó kiểm soát limit; cần helm-controller | Loại; manifest viết tay đã được tối giản đúng nhu cầu |
| 2 repo (source + config) như PTIT | Tách quyền, ArgoCD chỉ đọc repo config | Đồng bộ 2 repo, 2 PR cho 1 thay đổi, CI phải push chéo repo; 1 người không cần | Loại |
| Jsonnet/Tanka/kapp | Mạnh cho nhiều env | Thêm toolchain, không cần | Loại |

## Hệ quả

- **Tích cực**: manifest đọc trực tiếp, `kubectl kustomize` là bước CI nhanh; overlay local chỉ khác base ở namespace, image, ingress; CI bump tag chỉ sửa `newTag` trong `deploy/k8s/overlays/local/kustomization.yaml`; không cần Helm trong cluster hay CI; ArgoCD repo-server nhẹ (Kustomize built-in).
- **Tiêu cực / đánh đổi**:
  - Không có values schema/validation của Helm; thay đổi cấu hình phải sửa YAML từng file hoặc viết patch Kustomize. Với 1 env và ít service, chi phí thấp.
  - Thêm môi trường (staging/prod) sẽ cần overlay mới + patch; nếu khác biệt lớn (replica, resource, domain, secrets khác), có thể chuyển sang Helm khi đó — quyết định này không khóa đường: manifest YAML chuyển sang chart dễ dàng.
  - Observability manifest viết tay phải tự theo dõi version image (đã pin trong repo) thay vì `helm upgrade`.
  - Không có CRD/operator đồng nghĩa một số tính năng nâng cao (VM operator, Grafana operator) không có sẵn; không cần ở M1.
- **Khi nào xem lại**: cần nhiều môi trường với khác biệt lớn, hoặc muốn dùng operator để tự động hóa (ví dụ Grafana dashboards as CRD), hoặc đội ngũ đã quen Helm → chuyển app sang Helm chart, giữ nguyên cấu trúc thư mục.
