# ADR 0009 — Cloudflare Tunnel (cloudflared trên host) + Ingress Traefik HTTP

- **Trạng thái**: Chấp nhận (M1)
- **Ngày**: 2026-12-31

## Bối cảnh

Cần đưa Ký Ức ra Internet từ máy k3s đặt sau NAT/VM, không muốn mở inbound port hay quản lý cert trong cluster. Mô hình tham khảo của org `PTIT-DTL-Project/web-grading-system-deploy`: Ingress Traefik không có `tls:`, TLS/DNS ở Cloudflare edge, `cloudflared` chạy trên host và trỏ về Traefik. Người vận hành tự chạy `cloudflared tunnel run` với token của mình; repo chỉ cần Ingress Traefik + cấu hình app cho domain public.

## Quyết định

1. **`cloudflared` do người vận hành tự chạy trên host** (không nằm trong repo/cluster, không có script/systemd/token trong repo hay K8s Secret). Public hostname trỏ về Traefik: `http://127.0.0.1:80` (ServiceLB bind cổng 80) hoặc `http://127.0.0.1:<NodePort>`/`30566` (port-forward) khi VM chặn NodePort. Giữ `Host` header = public hostname.
2. **Ingress trong cluster chỉ HTTP**: `ingressClassName: traefik`, annotation `traefik.ingress.kubernetes.io/router.entrypoints: web`, **không có `tls:`**. Hostname theo service (quy ước `memory-saving-test1-<service>.vucongtuanduong.dpdns.org`): `memory-saving-test1-api...` (API gateway; `GET /` redirect sang FE), `memory-saving-test1-grafana...` (Grafana), `memory-saving-test1-argocd...` (ArgoCD). FE là Vercel custom domain `memory-saving-test1-fe...` (không qua Traefik). Nếu đổi domain thì sửa đồng bộ 3 Ingress + configmap (`KYUC_PUBLIC_BASE_URL`, `KYUC_FRONTEND_URL`) + `frontend/vercel.json` + CORS + Cloudflare + `.env`. Không cert-manager, không cert trong cluster, không mkcert cho đường chính.
3. **TLS/DNS/WAF ở Cloudflare edge**; app cấu hình theo góc nhìn browser: `KYUC_PUBLIC_BASE_URL=https://memory-saving-test1-api...`, `KYUC_FRONTEND_URL=https://memory-saving-test1-fe...`, `KYUC_COOKIE_SECURE=true`, CORS bucket thêm origin FE + `http://localhost:5173` (và preview domain nếu cần).
4. **Upload ảnh không qua tunnel**: browser PUT/GET trực tiếp Backblaze B2 bằng presigned URL (ADR 0002); tunnel chỉ phục vụ API. Giới hạn body Cloudflare không ảnh hưởng (app giới hạn 25 MiB).
5. **Giữ Traefik + ServiceLB** để route theo `Host` cho API/Grafana/ArgoCD. Nếu chỉ 1 app và không cần Grafana/ArgoCD hostname, phương án C (port-forward thẳng `kyuc-api`, k3s `--disable traefik`, bỏ Ingress) vẫn ghi trong docs.
6. **ArgoCD/Grafana được expose qua hostname riêng nhưng bắt buộc Cloudflare Access**: `deploy/argocd/install.sh` đặt `ARGOCD_SERVER_INSECURE=true` + apply `deploy/argocd/ingress.yaml` (HTTP backend vì TLS ở Cloudflare); Grafana có `deploy/k8s/observability/grafana/ingress.yaml` + `GF_SERVER_ROOT_URL`/`GF_SERVER_DOMAIN`. Với API host nếu bật Access phải bypass `/api/*` cho Vercel rewrite (hoặc dùng direct API mode).

## Phương án thay thế

| Phương án | Ưu | Nhược | Kết luận |
| --- | --- | --- | --- |
| Cloudflared trên host (bạn tự chạy) + Ingress HTTP (chọn) | 0 pod, 0 cert, không mở port/IP tĩnh, đúng mô hình PTIT; Cloudflare lo TLS/WAF/Access; Web Crypto có HTTPS | Tunnel là SPOF (1033); token ngoài repo do người vận hành giữ; phụ thuộc Cloudflare; debug nhiều tầng | **Chọn** |
| Cloudflared là Deployment trong cluster + token Secret | ArgoCD quản lý, tự restart theo cluster | +1 pod ~20–40 MiB, thêm Secret/manifest; khác yêu cầu người vận hành tự chạy | Không chọn ở M1 |
| cert-manager + Let's Encrypt + mở port 80/443 | Không phụ thuộc Cloudflare; TLS trong cluster | Cần IP public/mở port/NAT; +cert-manager 30–50 MiB; không có WAF/Access | Loại (mkcert chỉ là fallback nội bộ) |
| Ingress TLS tự ký (mkcert) | Chạy offline | Browser lạ không tin cert; không public được | Chỉ fallback |
| Reverse proxy nginx + Cloudflare proxy (không tunnel) | Quen thuộc | Vẫn cần mở port inbound; thêm nginx; không giải quyết NAT | Loại |

## Hệ quả

- **Tích cực**: không có secret/cert TLS trong Git hay cluster; hết hạn cert do Cloudflare; DDoS/WAF/Access miễn phí; 0 RAM cluster thêm; upload lớn không qua Cloudflare; cấu hình app gần như không đổi; repo không chứa token tunnel.
- **Tiêu cực / đánh đổi**:
  - **Single point of failure**: cloudflared chết → 1033 toàn bộ domain; cluster không biết; người vận hành tự đặt autostart (systemd/nohup) nếu muốn.
  - **Host mismatch** dễ lỗi: public hostname ≠ `host` Ingress → 404; đổi Origin Host Header → 404.
  - **Cookie Secure + HTTP**: test nhầm HTTP (port-forward) với cookie Secure → không đăng nhập được; local dev dùng `KYUC_COOKIE_SECURE=false` + `http://localhost:8080`.
  - **Cloudflare đọc được traffic** (TLS termination ở edge) — chấp nhận cho app cá nhân.
  - **Không có cert-manager** nên traffic trong cluster chỉ HTTP (ClusterIP, internal token bảo vệ).
  - **ArgoCD/Grafana** đã có Ingress + hostname riêng, nên **phải bật Cloudflare Access** cho 2 hostname này trước khi dùng; ArgoCD chạy insecure HTTP sau Traefik nên không được mở inbound port 80 trực tiếp ra Internet. Nhiều hostname/Access policy cần quản lý hơn mô hình chỉ 1 domain.
- **Khi nào xem lại**: muốn GitOps hoá cloudflared (Deployment + Secret) hoặc HA tunnel, hoặc cần TLS end-to-end trong cluster → cert-manager + Ingress TLS.
