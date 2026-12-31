# ADR 0001 — Neon Postgres Free làm database chính

- **Trạng thái**: Chấp nhận (M1)
- **Ngày**: 2026-12-31

## Bối cảnh

Ký Ức cần Postgres cho metadata ảnh, kỷ niệm, người/địa điểm/thẻ, outbox và job queue. Hạ tầng mục tiêu là 1 máy k3s 7.6 GB RAM, ưu tiên chi phí 0 đồng. Tự chạy Postgres trên cùng node tốn 150–300 MiB RAM + PVC + backup tự túc; Neon Free cung cấp Postgres managed miễn phí nhưng có ràng buộc rõ rệt (số liệu 2026):

- **1 GB storage / project**, 100 project, 10 branch; vượt storage → ghi bị từ chối.
- **100 CU-hours / tháng / project**; vượt → compute bị treo tới kỳ sau (dữ liệu còn nguyên).
- **5 GB public network transfer / tháng / project**.
- **Scale-to-zero bắt buộc** sau **5 phút** không có hoạt động, không tắt được; cold start vài trăm ms–vài giây.
- Autoscale tới 2 CU (~8 GB RAM), pooling tới 10.000 kết nối (pooler).

Nếu giữ DB thức liên tục ở mức nhỏ nhất 0.25 CU: 0.25 × 730h = **182.5 CU-hours/tháng > 100** → bị treo khoảng ngày 17. Vì vậy thiết kế phải **để DB ngủ thật sự khi không có người dùng**.

## Quyết định

1. Dùng **Neon Free** (1 project, 1 database, 4 schema, 4 role — xem [schema](../schema.md)).
2. Mọi service dùng **pool nhỏ**: `MaxConns` clamp 1..5 (K8s: gateway 4, catalog 4, worker 2, search-backup 1), `MinConns = 0`, `MaxConnIdleTime = 60s`, `MaxConnLifetime = 30m`. Tổng tối đa 11 kết nối < giới hạn pooler.
3. **Không có query nền khi idle**:
   - Outbox dispatcher và worker loop ngủ tới khi được `Notify` (sau commit/enqueue) hoặc hết `idle_fallback = 10 phút` (> 5 phút scale-to-zero). Hết việc là không còn transaction nào.
   - `/readyz` đọc cache atomic, không ping DB; `/healthz` luôn 200. Không có background ping/keepalive.
   - `/metrics` không query DB: gauge (`kyuc_storage_used_bytes`, `kyuc_outbox_pending`, `kyuc_jobs{status}`) cập nhật sau mutation/claim.
   - Không cron/backup chạy trong app ở M1; M5 backup cũng sẽ chạy theo lịch ngủ (ví dụ 1 lần/ngày) và tự đóng kết nối.
4. **Chịu cold start**: lỗi transient của Neon (SQLSTATE `57P03`, `08xxx`, `53300`, timeout/connection refused) được `db.IsTransient` nhận diện → trả 503 `database is warming up; retry shortly`; client HTTP retry + backoff; worker đẩy job về `queued` với backoff; migration Job có `backoffLimit` + ArgoCD retry.
5. **Không đưa ảnh vào Postgres** (dù có thể dùng bytea/object storage của Neon): ảnh đi thẳng Backblaze B2 qua presigned URL, giữ storage Neon dưới 1 GB và egress dưới 5 GB/tháng.

## Phương án thay thế

| Phương án | Ưu | Nhược | Kết luận |
| --- | --- | --- | --- |
| Neon Free | 0đ, managed, scale-to-zero, branching, Postgres thật | 1 GB, 100 CU-h, 5 GB egress, cold start, phụ thuộc mạng | **Chọn** |
| Postgres tự host trên k3s | Không cold start, không giới hạn egress | +150–300 MiB RAM, +PVC 5–10 GB, tự backup/upgrade, mất node = mất DB | Loại ở M1 |
| Supabase Free | Có auth/storage/API sẵn | 500 MB DB, project pause 7 ngày idle, khóa vào Supabase Auth/Storage | Loại (ta đã tự chủ auth/storage) |
| SQLite/Turso | Rất nhẹ | Không có Postgres features (generated columns, SKIP LOCKED, partial index), khó mở rộng | Loại |

## Hệ quả

- **Tích cực**: không tốn RAM cluster cho DB; chi phí 0đ; backup/HA cơ bản do Neon lo; schema/query vẫn chuẩn Postgres nên có thể chuyển sang Neon Launch/Scale hoặc Postgres tự host bằng cách đổi DSN, không sửa code.
- **Tiêu cực / đánh đổi**:
  - Request đầu tiên sau idle chậm vài trăm ms–vài giây → UI cần thông báo thân thiện (đã có ở trang login/ngày: lỗi 503 hiển thị "hệ thống đang đánh thức cơ sở dữ liệu, thử lại").
  - 100 CU-hours/tháng: nếu dùng liên tục ~13h/ngày ở 0.25 CU sẽ cạn. App cá nhân vài chục phút/ngày thì an toàn (ước tính < 10 CU-hours/tháng). Theo dõi bằng dashboard "Neon cold start — DB connect" và trang billing Neon.
  - 5 GB egress: metadata nhỏ; ảnh không qua Neon nên không tốn egress. Nếu sau này thêm search trả nhiều kết quả, cần phân trang.
  - Giới hạn 1 GB: xem ước tính dung lượng ở [schema.md](../schema.md#7-dung-lượng-ước-tính-neon-free-1-gb); cần prune `outbox_events`, `job_attempts`, `sessions` hết hạn ở M5.
  - Phụ thuộc nhà cung cấp ngoài cluster: mất mạng → app 503; dữ liệu nằm ngoài máy nhà. Giảm thiểu bằng M5 backup dump catalog + kiểm tra khôi phục định kỳ.
- **Khi nào xem lại**: khi DB thức > 13h/ngày thường xuyên, storage > 700 MB, hoặc cần latency ổn định không cold start → chuyển sang Neon Launch (tắt scale-to-zero, $0.106/CU-hour) hoặc Postgres self-host (khi đó tăng RAM cluster hoặc dùng máy khác).
