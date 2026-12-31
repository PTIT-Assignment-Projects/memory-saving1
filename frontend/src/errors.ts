import { ApiError } from './api'

export function describeError(err: unknown): string {
  if (err instanceof ApiError) {
    if (err.status === 0) return 'Không kết nối được máy chủ. Kiểm tra mạng rồi thử lại.'
    if (err.status === 401) return 'Phiên đăng nhập đã hết hạn hoặc thông tin đăng nhập không đúng.'
    if (err.status === 429) return 'Bạn thử quá nhiều lần. Đợi vài phút rồi thử lại nhé.'
    if (err.code === 'database_warming' || (err.status === 503 && err.message.includes('warming'))) {
      return 'Cơ sở dữ liệu đang được đánh thức sau thời gian nghỉ. Thử lại sau vài giây.'
    }
    if (err.code === 'upload_not_found') return 'Ảnh chưa có trên storage. Hãy thử tải lên lại.'
    if (err.status === 503) return 'Hệ thống đang khởi động lại hoặc quá tải. Thử lại sau ít giây.'
    return err.message
  }
  if (err instanceof Error) return err.message
  return 'Có lỗi xảy ra. Thử lại nhé.'
}
