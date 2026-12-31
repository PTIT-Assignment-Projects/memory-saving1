# ADR 0002 — Upload ảnh trực tiếp bằng presigned URL, không proxy qua pod

- **Trạng thái**: Chấp nhận (M1)
- **Ngày**: 2026-12-31

## Bối cảnh

Ảnh gốc 5–25 MB. Nếu upload qua `kyuc-api` rồi API đẩy lên Backblaze B2: bytes đi qua pod (tốn RAM/CPU, giới hạn body, dễ timeout), qua cluster ingress (tăng băng thông vào node), và nếu lưu vào Postgres sẽ đốt 1 GB Neon + 5 GB egress rất nhanh. Người dùng cần thấy tiến độ upload và không muốn ảnh bị đổi nội dung sau khi lưu.

## Quyết định

1. **Browser PUT trực tiếp** lên Backblaze B2 bằng **presigned PUT URL** (TTL 10 phút) do `kyuc-api` ký bằng credentials đọc từ K8s Secret. Presigned URL ký cả `Content-Type` để object không bị đổi loại; object key bất biến `originals/sha256/aa/bb/<sha256>.<ext>`.
2. **Browser tự tính SHA-256** bằng Web Crypto (`crypto.subtle.digest`) trước khi gọi `POST /api/v1/assets/presign`. Cần secure context (HTTPS hoặc `http://localhost`).
3. **Dedupe theo sha256** ở `catalog.assets` (`sha256 UNIQUE`): nếu đã `ready`/`verified` → trả `upload_required=false` + asset id, không upload lại; nếu `failed` → reset `pending` và cấp presigned URL mới; nếu `pending` → cấp lại URL.
4. **Complete sau upload**: `POST /api/v1/assets/{id}/complete`. Gateway `StatObject` kiểm tra object tồn tại (chưa upload → 409 `upload_not_found`), rồi `catalog` chuyển `ready` + ghi outbox `asset.uploaded` **trong cùng transaction**.
5. **Worker verify lại**: stream object từ storage, tính lại SHA-256 (sai → asset `failed`, job `dead`), đọc EXIF/GPS/kích thước (buffer 512 KiB đầu), PATCH kết quả về catalog. Ảnh chỉ được coi là `verified` sau bước này.
6. **Storage Router** ở catalog chọn provider: duyệt `KYUC_STORAGE_PROVIDERS` (cấu hình hiện tại chỉ `b2`), dùng provider đầu tiên có `used < soft_cap(0.9) × quota`; nếu tất cả vượt cap vẫn dùng provider cuối để không chặn upload, alert 80%/90% đã báo trước. Gateway và worker giữ credentials để ký/đọc; catalog chỉ giữ tên provider/bucket/quota.

## Phương án thay thế

| Phương án | Ưu | Nhược | Kết luận |
| --- | --- | --- | --- |
| Presigned PUT trực tiếp (chọn) | 0 bytes qua pod, tiến độ thật bằng XHR, nhanh, pod nhẹ | Cần CORS bucket đúng; browser cần secure context; tin hash client (worker verify lại) | **Chọn** |
| Proxy qua `kyuc-api` | Không cần CORS, kiểm soát toàn bộ | Tốn RAM/CPU pod, giới hạn body, timeout, tăng tải ingress, khó resume | Loại |
| Multipart upload qua presigned | Hỗ trợ file rất lớn, resume | Phức tạp (initiate/parts/complete), ảnh ≤25 MB không cần | M2+ nếu cần video/RAW |
| Lưu ảnh trong Postgres (bytea/Neon object storage) | 1 nơi dữ liệu, transaction đơn giản | Đốt 1 GB storage + 5 GB egress Neon, chậm, phình backup | Loại |

## Hệ quả

- **Tích cực**: pod chỉ ký URL và xử lý JSON vài KB; upload 25 MB không làm tăng RSS đáng kể; ảnh không bao giờ đi qua Neon; dedupe tiết kiệm storage; object key bất biến thuận lợi cache/backup.
- **Tiêu cực / đánh đổi**:
  - **Bắt buộc CORS** trên bucket: `AllowedOrigins` = origin app, `AllowedMethods` `PUT,GET,HEAD`, `AllowedHeaders` `Content-Type`, `ExposeHeaders` `ETag`. Thiếu CORS → browser báo lỗi mạng dù presigned URL đúng (curl vẫn chạy, dễ đánh lừa khi test).
  - **Tin hash từ client**: browser có thể gửi sha256 giả để trùng asset khác → worker verify SHA-256 thật và đánh `failed` nếu lệch; asset `failed` không gắn được vào memory.
  - **Tính hash trước khi upload** tốn thêm thời gian đọc file (vài trăm ms cho ảnh 25 MB); chấp nhận được và cho phép dedupe trước khi tốn băng thông upload.
  - **Presigned GET** (TTL 15 phút) cho trang ngày: ảnh không public; URL hết hạn phải refresh trang. Nếu sau này muốn cache CDN lâu hơn, có thể chuyển sang public bucket + tên khó đoán hoặc Cloudflare Worker ký — xem lại ở M2.
  - Không có resumable upload; mất mạng giữa chừng phải upload lại từ đầu (XHR báo lỗi, người dùng bấm thử lại; presigned URL còn hạn 10 phút).
  - Thumbnail chưa có ở M1 (trang ngày tải ảnh gốc qua presigned GET); M2 worker sinh `variant='thumb'` để giảm băng thông.
- **Khi nào xem lại**: cần upload file > 100 MB/video → multipart presigned; cần ảnh public lâu dài → CDN + URL ký; cần bảo mật hơn → presigned PUT kèm `Content-MD5`/`x-amz-checksum-sha256` để storage tự từ chối hash sai.
