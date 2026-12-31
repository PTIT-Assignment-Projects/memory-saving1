# ADR 0007 — Secrets tạo thủ công bằng script, không commit, chưa dùng Sealed Secrets/SOPS

- **Trạng thái**: Chấp nhận (M1) — xem lại khi có nhiều người vận hành
- **Ngày**: 2026-12-31

## Bối cảnh

Cần cấp cho cluster: 4 DSN Neon (mỗi service một role), `KYUC_INTERNAL_TOKEN`, 2 khóa Backblaze B2 (access key + secret), mật khẩu admin Grafana, tuỳ chọn pull secret GHCR và TLS cert local. Yêu cầu: không có secret thật trong Git, không lộ qua log/CI, đơn giản để 1 người vận hành trên 1 máy. GitOps đòi hỏi manifest trong Git nhưng K8s Secret base64 **không phải mã hoá** — commit Secret thô là lộ.

## Quyết định

1. **Không commit Secret thật**; repo chỉ có placeholder trong `deploy/k8s/base/configmap.yaml` và `.env.example`.
2. **`scripts/create-secrets.sh`** đọc biến môi trường hoặc file `.env` (hoặc `.env.secrets`; đã gitignore) rồi `kubectl create secret ... --dry-run=client -o yaml | kubectl apply -f -` (idempotent) tạo:
   - `kyuc-gateway-db`, `kyuc-catalog-db`, `kyuc-media-db`, `kyuc-search-backup-db` (key `database-url`)
   - `kyuc-internal` (key `token`)
   - `kyuc-storage` (keys `b2-access-key-id`, `b2-secret-access-key` — chỉ Backblaze B2)
   - `grafana-admin` (key `password`; tự sinh nếu không đặt `GRAFANA_ADMIN_PASSWORD`, in ra một lần để lưu lại)
   - `kyuc-ghcr` (docker-registry, chỉ khi đặt `GHCR_USERNAME` + `GHCR_PULL_TOKEN`)
   - Tạo luôn namespace `kyuc`, `observability` (đảm bảo PreSync hook Job có namespace).
3. Script **không nằm trong GitOps**: ArgoCD không quản lý các Secret này; `kubectl apply` của ArgoCD không xoá chúng vì không có trong manifest (không dùng prune cho Secret ngoài repo). Khi rotate: chạy lại script rồi `kubectl rollout restart` Deployment liên quan (hoặc đợi pod restart).
4. **TLS**: đường chính dùng Cloudflare Tunnel — TLS kết thúc ở Cloudflare edge, **không có cert/secret TLS trong cluster** ([ADR 0009](0009-cloudflare-tunnel.md)). `scripts/mkcert-local.sh` chỉ là fallback nội bộ khi không dùng Cloudflare (tạo Secret TLS `kyuc-local-tls` trong namespace `kyuc`); không commit cert/key.
5. CI **không cần secret** để build/test (Postgres service dùng user/pass test cố định `kyuc`/`kyuc`; `GITHUB_TOKEN` mặc định đủ push GHCR). Không có secret thật trong GitHub Actions secrets ở M1.
6. Khi cần GitOps hoá secret: thêm **SOPS + age** (mã hoá file, ArgoCD plugin hoặc KSOPS) hoặc **Sealed Secrets** (controller + `kubeseal`, chỉ cluster giải mã được) — ghi lại như bước M2+.

## Phương án thay thế

| Phương án | Ưu | Nhược | Kết luận |
| --- | --- | --- | --- |
| Script tạo K8s Secret thủ công (chọn) | 0 pod thêm; đơn giản; không secret trong Git; phù hợp 1 người/1 máy | Không declarative, rotate thủ công, không audit trail trong Git, ai có quyền cluster đọc được | **Chọn M1** |
| Sealed Secrets | Secret mã hoá commit được, GitOps đầy đủ | +1 controller (~30–50 MiB RAM), cần `kubeseal` + quản lý private key (backup!), rotate phức tạp | M2+ nếu cần |
| SOPS + age (KSOPS) | Không cần pod giải mã (ArgoCD plugin), file mã hoá trong Git | Cần plugin trong repo-server image (ArgoCD upstream không có sẵn) hoặc initContainer; quản lý age key; CI cần key để mã hoá | M2+ nếu cần |
| External Secrets Operator + Vault/Infisical | Tập trung, rotate tự động | +operator (~50–100 MiB) + secret store ngoài; overkill | Loại |
| Commit Secret base64 | Đơn giản nhất | Lộ bí mật trong Git history; không thể "xoá" khỏi lịch sử dễ dàng | Cấm |
| Secret trong CI đẩy thẳng `kubectl apply` | Tự động | CI cần kubeconfig quyền ghi cluster → rủi ro lớn, trái GitOps | Loại |

## Hệ quả

- **Tích cực**: không có secret thật trong repo/CI; script idempotent, dễ chạy lại khi rotate; Grafana tự sinh mật khẩu mạnh; namespace được tạo trước khi ArgoCD sync; chi phí RAM 0.
- **Tiêu cực / đánh đổi**:
  - **Không declarative**: sau khi xoá cluster hoặc chuyển máy, phải chạy lại `create-secrets.sh` với `.env`/`.env.secrets` còn giữ; nếu mất file và không lưu password manager thì phải reset mật khẩu DB/bucket (Neon/B2 cho phép tạo key mới).
  - **Rotate thủ công**: đổi Neon password/B2 key → sửa `.env`/`.env.secrets` → chạy lại script → `kubectl rollout restart deployment -n kyuc` (và `search-backup`). Chưa tự động.
  - **Ai có quyền đọc Secret trong namespace đọc được** (mặc định cluster-admin/người có kubeconfig); máy cá nhân 1 người nên chấp nhận; nên bảo vệ `~/.kube/config` và file `.env`/`.env.secrets` (chmod 600).
  - **ArgoCD không quản lý Secret**: lệch giữa repo và cluster ở phần Secret là có chủ đích; tài liệu runbook phải ghi rõ bước chạy script.
  - **Grafana admin password** chỉ in một lần khi tạo; nếu quên phải `kubectl -n observability get secret grafana-admin -o jsonpath=...` (hoặc reset).
  - Secret trong env pod (không mount file) → nếu ai đọc được `/proc` hoặc `kubectl describe pod` chỉ thấy tên Secret, không thấy value; nhưng `kubectl exec` vào pod (distroless, không shell) hạn chế.
- **Khi nào xem lại**: có người thứ hai vận hành, cần rotate tự động, hoặc muốn toàn bộ trạng thái cluster tái tạo từ Git không cần bước tay → chuyển sang SOPS+age (không tốn RAM cluster) hoặc Sealed Secrets (tốn ~30–50 MiB).
