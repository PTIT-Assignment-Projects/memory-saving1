# ADR 0006 — CI commit bump image tag, không dùng ArgoCD Image Updater

- **Trạng thái**: Chấp nhận (M1)
- **Ngày**: 2026-12-31

## Bối cảnh

Cần tự động đưa image mới lên cluster sau mỗi commit main, có lịch sử rõ ràng và rollback được. Các lựa chọn phổ biến: (a) CI build/push rồi commit cập nhật tag trong manifest (như repo PTIT bump `values-stg.yaml`), (b) ArgoCD Image Updater theo dõi registry và tự sửa manifest, (c) ArgoCD sync theo tag `:latest`/`main` (không pin). Ràng buộc: 1 node 7.6 GB, không muốn thêm pod/quyền registry, cần biết chính xác commit nào đang chạy.

## Quyết định

1. **Tag bất biến** `sha-<7 ký tự đầu commit>`; không dùng `:latest`. Image chỉ build `linux/amd64`.
2. Workflow `image` (sau khi test/migrations/sqlc/manifests xanh) build/push `ghcr.io/<owner>/kyuc:sha-xxxxxxx` bằng `GITHUB_TOKEN` (`packages: write`), rồi `sed` cập nhật `newName`/`newTag` trong `deploy/k8s/overlays/local/kustomization.yaml`, commit `chore(deploy): pin kyuc image to sha-xxxxxxx [skip ci]`, push `HEAD:main` với retry `git pull --rebase origin main` tối đa 3 lần.
3. **ArgoCD** chỉ sync từ Git (app-of-apps, `prune: true`, `selfHeal: true`); không cài Image Updater, không cấp quyền ghi registry cho cluster.
4. **Rollback** = `git revert` commit (bump hoặc feature) → CI build image cho commit revert → bump tag mới → ArgoCD sync. Có thể rollback tạm trong ArgoCD UI nhưng Git là nguồn sự thật.
5. Workflow `paths-ignore` file overlay bump + docs/md để tránh chạy lại CI do chính commit bump (ngoài ra commit do `GITHUB_TOKEN` push không kích hoạt workflow).

## Phương án thay thế

| Phương án | Ưu | Nhược | Kết luận |
| --- | --- | --- | --- |
| CI commit bump tag (chọn) | 0 pod thêm; audit trail trong Git; rollback bằng revert; không cấp quyền registry cho cluster; đơn giản, dễ hiểu | CI cần `contents: write`; commit bump có thể đụng branch protection; mỗi deploy tốn 1 commit | **Chọn** |
| ArgoCD Image Updater | Tự động theo dõi registry, không cần CI commit | +1 pod/controller (~30–60 MiB + RBAC ghi manifest/registry); cấu hình annotation; khó debug hơn; vẫn cần tag bất biến | Loại vì RAM/phức tạp |
| ArgoCD theo dõi tag `:latest` | Không cần bump commit | Không biết commit nào đang chạy, rollback khó, ArgoCD so sánh image tag dễ sai, không đảm bảo tính bất biến | Loại |
| CI gọi `argocd app sync` trực tiếp | Không cần commit bump | Cần credentials ArgoCD trong CI, phá GitOps (cluster lệch Git), khó audit | Loại |
| ArgoCD + Kargo/Kepler | Pipeline promotion nhiều stage | Thêm thành phần, overkill cho 1 env | Loại |

## Hệ quả

- **Tích cực**: mỗi thay đổi deploy là 1 commit nhỏ, dễ revert; image tag bất biến cho phép cache layer và rollback chính xác; CI là nơi duy nhất có quyền ghi image; cluster chỉ cần quyền đọc Git; ArgoCD tự phát hiện `newTag` lệch → sync.
- **Tiêu cực / đánh đổi**:
  - Cần `contents: write` trong job `image` (workflow mặc định `contents: read`); nếu branch protection chặn push trực tiếp, bot sẽ fail sau 3 lần retry → cần cho phép `github-actions[bot]` bypass hoặc dùng GitHub App/PAT.
  - Push chen ngang giữa lúc build và bump có thể gây conflict; retry rebase 3 lần xử lý trường hợp thường gặp, nếu vẫn fail thì CI đỏ và người dùng chạy lại workflow.
  - Commit bump tạo thêm 1 commit mỗi deploy main (nhiễu lịch sử); có thể gộp bằng squash merge cho feature.
  - CI build image cho mọi PR (không push) tốn thời gian runner nhưng bắt lỗi Dockerfile sớm.
  - Chỉ amd64: nếu chuyển sang node ARM cần thêm platform vào build (chậm hơn hoặc runner ARM).
  - Không có tự động rollback khi deploy lỗi; ArgoCD sync fail sẽ giữ nguyên bản cũ một phần (PreSync fail) hoặc rollout kẹt (cần `kubectl rollout undo` tạm hoặc `git revert`).
- **Khi nào xem lại**: nhiều môi trường/nhiều lần deploy mỗi ngày → cân nhắc Image Updater hoặc promotion pipeline; cần multi-arch → thêm `linux/arm64`; cần supply-chain security → thêm cosign/generate provenance (không ảnh hưởng RAM cluster).
