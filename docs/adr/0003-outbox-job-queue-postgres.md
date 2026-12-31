# ADR 0003 — Transactional outbox + Postgres job queue thay vì Redis/Kafka

- **Trạng thái**: Chấp nhận (M1)
- **Ngày**: 2026-12-31

## Bối cảnh

Sau khi ảnh upload xong, cần một worker xác minh SHA-256/EXIF rồi cập nhật catalog. Các bước phải đảm bảo: không mất event khi API/catalog crash giữa chừng, không xử lý trùng gây sai dữ liệu, retry được khi worker/storage lỗi, và không đánh thức Neon khi idle. Hạ tầng chỉ có Postgres (Neon) và 4 service nhỏ trên 1 node; mỗi pod thêm tốn RAM.

## Quyết định

1. **Transactional outbox** trong schema `catalog` (`outbox_events`): `CompleteAsset` ghi `assets.status='ready'` + `INSERT outbox_events` trong **cùng transaction**. Không có event nếu transaction rollback; không mất event nếu process chết sau commit.
2. **Dispatcher trong tiến trình `kyuc-catalog`** (không phải service thứ 5): claim batch bằng `FOR UPDATE SKIP LOCKED` (`outbox_events_pending_idx` partial), gửi `POST /internal/events` sang worker kèm token nội bộ, thành công đánh `published_at`, lỗi tăng `attempts` + `next_attempt_at = now + min(5s × 2^(n-1), 5m)`. Event không bị xoá khi lỗi kéo dài (không mất dữ liệu); alert qua `kyuc_outbox_pending`.
3. **Postgres job queue** trong schema `media` (`jobs`, `job_attempts`): worker nhận event, `INSERT ... ON CONFLICT (event_id) DO NOTHING` (idempotent theo event id), claim `FOR UPDATE SKIP LOCKED` (`jobs_claim_idx` partial), tăng `attempts`, ghi `job_attempts`. Lỗi → `run_at = now + min(10s × 2^(attempt-1), 10m)`; `attempts >= max_attempts (5)` → `dead` + alert; job `running` quá 5 phút bị requeue khi worker start.
4. **Ngủ khi rỗng**: dispatcher và worker đều có `Notify()` channel đánh thức ngay sau commit/enqueue, và `idle_fallback = 10 phút` (> 5 phút scale-to-zero của Neon). Không poll mỗi giây.
5. **`jobs` ở schema `media`, không ở `catalog`**: giữ nguyên tắc mỗi bảng một chủ sở hữu (worker ghi `media`, catalog ghi `catalog`); đánh đổi là worker gọi HTTP catalog để lấy/ cập nhật asset thay vì join SQL.

## Phương án thay thế

| Phương án | Ưu | Nhược | Kết luận |
| --- | --- | --- | --- |
| Outbox + job queue trên Postgres (chọn) | Không thêm pod/dịch vụ; transaction ACID; `SKIP LOCKED` đủ cho 1 worker; quan sát bằng SQL | Poll nhẹ mỗi 10 phút khi rỗng; tải ghi vào Neon; không có fan-out/pubsub đa consumer | **Chọn** |
| Redis (Streams/List) | Nhanh, pubsub, TTL | +1 pod 50–100 MiB + PVC/backup; vẫn cần outbox để không mất event; thêm dependency phải giải thích | Loại |
| Kafka/NATS/RabbitMQ | Throughput lớn, decouple nhiều consumer | 200 MiB–1 GB RAM, vận hành phức tạp, overkill cho lưu lượng cá nhân | Loại |
| Gọi worker trực tiếp từ API (không outbox) | Đơn giản | Mất event khi crash/timeout; không retry; API chậm theo worker | Loại |
| Trigger Postgres `LISTEN/NOTIFY` xuyên tiến trình | Độ trễ thấp | Worker/catalog giữ kết nối thường trực → Neon không scale-to-zero; mất notify khi không listen | Không dùng; thay bằng `Notify` trong tiến trình + fallback |

## Hệ quả

- **Tích cực**: không mất event; worker idempotent; retry có backoff, dead-letter rõ ràng; không thêm RAM; dễ debug bằng `SELECT * FROM catalog.outbox_events WHERE published_at IS NULL` / `media.jobs WHERE status='dead'`; không giữ kết nối thường trực nên Neon ngủ được.
- **Tiêu cực / đánh đổi**:
  - **Độ trễ khi có việc**: gần như tức thời trong tiến trình nhờ `Notify` sau commit; nếu worker chết, event nằm chờ tới lần fallback 10 phút (hoặc restart pod). Với ảnh cá nhân, chấp nhận được.
  - **Hai lần ghi DB** (catalog + media) và một chặng HTTP; nếu worker down lâu, `outbox_events.pending` tăng và dispatcher retry tối đa mỗi 5 phút — alert `kyuc_outbox_pending` (có trong dashboard) phát hiện.
  - **Outbox không có dead-letter**: event lỗi mãi sẽ retry mãi (cap 5 phút) để không mất dữ liệu; cần xử lý thủ công nếu payload lỗi vĩnh viễn (hiếm vì payload do catalog tạo).
  - **Không fan-out**: một event chỉ tới worker; nếu M2 cần thêm consumer (ví dụ search index) thì worker hoặc catalog phát thêm event/queue riêng.
  - **DB là điểm nghẽn ghi**: mỗi ảnh ~4–6 câu lệnh ghi; Neon Free đủ cho lưu lượng cá nhân, nhưng nếu thành multi-user đông cần xem lại.
- **Khi nào xem lại**: cần nhiều consumer, throughput > vài trăm job/phút, hoặc độ trễ dưới giây khi worker chết → thêm Redis/NATS; khi đó giữ outbox làm nguồn phát.
