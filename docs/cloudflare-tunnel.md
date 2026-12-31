# Cloudflare Tunnel + Ingress Traefik (hostname theo service)

Đường ra Internet của Ký Ức dùng **Cloudflare Tunnel**: `cloudflared` chạy trên host (bạn tự chạy `cloudflared tunnel run` với token của bạn), trỏ các public hostname về **Traefik** của k3s; Traefik nhận HTTP và route theo `Host` tới service tương ứng. Repo **không** quản lý token/tunnel/cloudflared — chỉ có Ingress Traefik (HTTP) + cấu hình app cho các hostname.

Quy ước hostname (service-prefixed):

| Dịch vụ | Hostname | Đường đi | Ghi chú |
| --- | --- | --- | --- |
| API gateway | `memory-saving-test1-api.vucongtuanduong.dpdns.org` | Cloudflare → cloudflared → Traefik → `kyuc-api:8080` | FE rewrite `/api/*` gọi host này; gateway chỉ phục vụ API, `GET /` redirect 302 sang FE |
| Frontend React | `memory-saving-test1-fe.vucongtuanduong.dpdns.org` | Cloudflare DNS → Vercel custom domain | **Không** qua Traefik/cloudflared; Vercel rewrite `/api/*` → API gateway |
| Grafana | `memory-saving-test1-grafana.vucongtuanduong.dpdns.org` | Cloudflare → cloudflared → Traefik → `grafana:3000` | **Bắt buộc Cloudflare Access** |
| ArgoCD | `memory-saving-test1-argocd.vucongtuanduong.dpdns.org` | Cloudflare → cloudflared → Traefik → `argocd-server:80` (HTTP, insecure) | **Bắt buộc Cloudflare Access** |

Mô hình tham khảo org `PTIT-DTL-Project/web-grading-system-deploy`: Ingress không có `tls:`, TLS/DNS ở Cloudflare edge, cloudflared trên host trỏ về Traefik; điểm khác: FE React deploy Vercel riêng và ArgoCD/Grafana có hostname riêng phía sau Cloudflare Access.

## 1. Luồng request

```mermaid
flowchart LR
  B["Browser"]
  B -->|"https://memory-saving-test1-fe... (HTML/JS/CSS)"| VC["Vercel CDN<br/>React SPA"]
  B -->|"GET/POST /api/* (same-origin trên FE)"| VC
  VC -->|"rewrite /api/:path*"| CF["Cloudflare edge<br/>TLS · DNS · WAF · Access"]
  B -->|"https://memory-saving-test1-api... (direct API)"| CF
  B -->|"https://memory-saving-test1-grafana... (Access)"| CF
  B -->|"https://memory-saving-test1-argocd... (Access)"| CF
  CF -->|"tunnel outbound — cloudflared bạn tự chạy trên host"| CFD["cloudflared (host)"]
  CFD -->|"HTTP http://127.0.0.1:80 (hoặc NodePort/port-forward)<br/>Host = public hostname"| TR["Traefik (k3s) entrypoint web"]
  TR -->|"host: ...-api"| API["kyuc-api:8080"]
  TR -->|"host: ...-grafana"| GF["grafana:3000"]
  TR -->|"host: ...-argocd"| ARGO["argocd-server:80"]
  API --> CAT["kyuc-catalog"]
  CAT --> NEON[("Neon")]
  B -->|"PUT/GET presigned URL — KHÔNG qua Vercel/tunnel"| S3[("Backblaze B2")]
```

- **TLS kết thúc ở Cloudflare**; Traefik chỉ dùng entrypoint `web` (HTTP 80); các Ingress không có `tls:`; không cần cert-manager/mkcert.
- **FE trên Vercel** dùng custom domain `memory-saving-test1-fe...`; trình duyệt gọi `/api/*` same-origin trên domain FE, Vercel rewrite sang `https://memory-saving-test1-api.vucongtuanduong.dpdns.org/api/*` (đi qua Cloudflare edge → tunnel → Traefik → `kyuc-api`). Cookie session là first-party trên domain FE (`HttpOnly`, `SameSite=Lax`), **không cần CORS gateway** khi `KYUC_FRONTEND_ORIGINS` rỗng.
- **Upload ảnh đi trực tiếp browser → Backblaze B2** bằng presigned URL, không qua Vercel/tunnel/Cloudflare (tunnel chỉ phục vụ API). Giới hạn body của Cloudflare không ảnh hưởng (app giới hạn 25 MiB). Bucket CORS B2 phải chứa origin FE `https://memory-saving-test1-fe...`, `http://localhost:5173` khi dev, và preview domain Vercel nếu upload trên preview.
- **Web Crypto** cần secure context: HTTPS từ Vercel đáp ứng; local dev dùng `http://localhost:5173` cũng được coi là secure context.
- **ArgoCD** chạy `ARGOCD_SERVER_INSECURE=true` (HTTP) để Traefik → service port 80; chỉ nên dùng khi hostname được bảo vệ bằng Cloudflare Access. Port-forward dự phòng: `kubectl -n argocd port-forward svc/argocd-server 8080:80` → `http://localhost:8080`.
- **Grafana** có `GF_SERVER_ROOT_URL`/`GF_SERVER_DOMAIN` trỏ hostname public; ingress ở namespace `observability`.

## 2. Ingress trong repo

### 2.1 API gateway — `deploy/k8s/overlays/local/ingress.yaml`

```yaml
apiVersion: networking.k8s.io/v1
kind: Ingress
metadata:
  name: kyuc
  annotations:
    traefik.ingress.kubernetes.io/router.entrypoints: web
spec:
  ingressClassName: traefik
  rules:
    - host: memory-saving-test1-api.vucongtuanduong.dpdns.org
      http:
        paths:
          - path: /
            pathType: Prefix
            backend:
              service:
                name: kyuc-api
                port:
                  number: 8080
```

### 2.2 Grafana — `deploy/k8s/observability/grafana/ingress.yaml`

- Host `memory-saving-test1-grafana.vucongtuanduong.dpdns.org` → `grafana:3000` (namespace `observability`), cùng annotation `router.entrypoints: web`, không `tls:`.
- `deploy/k8s/observability/grafana/deployment.yaml` đặt `GF_SERVER_ROOT_URL=https://memory-saving-test1-grafana.vucongtuanduong.dpdns.org` và `GF_SERVER_DOMAIN=memory-saving-test1-grafana.vucongtuanduong.dpdns.org`.
- Ingress được tạo bởi app `kyuc-observability`; nếu chạy `setup.sh --without-observability` thì không có Grafana/Ingress này.

### 2.3 ArgoCD — `deploy/argocd/ingress.yaml`

- Host `memory-saving-test1-argocd.vucongtuanduong.dpdns.org` → `argocd-server:80` (namespace `argocd`), annotation `router.entrypoints: web`, không `tls:`.
- `deploy/argocd/install.sh` tự:
  - đặt `ARGOCD_SERVER_INSECURE=true` trên `deployment/argocd-server` (bắt buộc để Traefik nói HTTP tới port 80; không dùng HTTPS backend);
  - apply `deploy/argocd/ingress.yaml`;
  - vẫn bootstrap `kyuc-root` như trước.

Repo đã đặt sẵn 3 hostname trên (khớp quy ước `memory-saving-test1-<service>.vucongtuanduong.dpdns.org`). Nếu đổi domain, sửa đồng bộ:

1. `host` trong `deploy/k8s/overlays/local/ingress.yaml`, `deploy/k8s/observability/grafana/ingress.yaml`, `deploy/argocd/ingress.yaml`.
2. `KYUC_PUBLIC_BASE_URL` + `KYUC_FRONTEND_URL` trong `deploy/k8s/base/configmap.yaml` (giữ `KYUC_COOKIE_SECURE: "true"`) + `GF_SERVER_ROOT_URL`/`GF_SERVER_DOMAIN` trong `deploy/k8s/observability/grafana/deployment.yaml`.
3. `frontend/vercel.json`: `destination` của rewrite `/api/:path*` → `https://<api-hostname>/api/:path*`.
4. Vercel custom domain cho FE (`memory-saving-test1-fe...`) + Cloudflare DNS CNAME.
5. CORS bucket Backblaze B2: origin FE, `http://localhost:5173` (và preview domain nếu cần).
6. Cloudflare Zero Trust: các public hostname API/Grafana/ArgoCD trỏ về Traefik; giữ **Origin Host Header mặc định** (= public hostname).
7. `.env` (và `.env.example`) phần hostname để đối chiếu khi khai báo.

## 3. Cloudflare Tunnel trỏ về đâu?

Trong Cloudflare Zero Trust → Networks → Tunnels → Public hostnames của tunnel, thêm từng hostname:

| Public hostname | Service | Đích / ghi chú |
| --- | --- | --- |
| `memory-saving-test1-api.vucongtuanduong.dpdns.org` | HTTP | `127.0.0.1:80` (Traefik qua ServiceLB) — hoặc `127.0.0.1:<NodePort>`/`30566` nếu VM chặn cổng 80 |
| `memory-saving-test1-grafana.vucongtuanduong.dpdns.org` | HTTP | `127.0.0.1:80` — **bật Cloudflare Access** cho hostname này |
| `memory-saving-test1-argocd.vucongtuanduong.dpdns.org` | HTTP | `127.0.0.1:80` — **bật Cloudflare Access** cho hostname này |
| `memory-saving-test1-fe.vucongtuanduong.dpdns.org` | — | **Không** thêm vào tunnel; cấu hình Vercel custom domain + Cloudflare DNS CNAME → `cname.vercel-dns.com` (DNS-only nếu Vercel yêu cầu) |

Nếu VM/Firecracker chặn cổng 80 hoặc NodePort:

- Lấy NodePort Traefik: `kubectl -n kube-system get svc traefik -o jsonpath='{range .spec.ports[*]}{.name}: port={.port} nodePort={.nodePort}{"\n"}{end}'`
- Hoặc chạy nền `kubectl -n kube-system port-forward svc/traefik 30566:80 --address 127.0.0.1` rồi trỏ public hostname về `http://127.0.0.1:30566`.
- Phương án chỉ 1 app (bỏ Traefik): chỉ phù hợp nếu không cần Grafana/ArgoCD hostname; xem lại [ADR 0009](adr/0009-cloudflare-tunnel.md).

Kiểm tra sau khi `cloudflared tunnel run` chạy:

```bash
# API gateway
curl -sS https://memory-saving-test1-api.vucongtuanduong.dpdns.org/healthz      # {"status":"ok"}
curl -sSI https://memory-saving-test1-api.vucongtuanduong.dpdns.org/ | head -5   # 302 Location: https://memory-saving-test1-fe...
curl -sS -H 'Host: memory-saving-test1-api.vucongtuanduong.dpdns.org' http://127.0.0.1:80/healthz

# FE (Vercel custom domain) + rewrite /api
curl -sSI https://memory-saving-test1-fe.vucongtuanduong.dpdns.org/ | head -5
curl -sS https://memory-saving-test1-fe.vucongtuanduong.dpdns.org/api/v1/auth/me   # 401 JSON từ gateway

# Grafana / ArgoCD (qua Access nếu đã bật; curl sẽ bị 302 về trang Access nếu chưa có cookie)
curl -sSI https://memory-saving-test1-grafana.vucongtuanduong.dpdns.org/ | head -5
curl -sSI https://memory-saving-test1-argocd.vucongtuanduong.dpdns.org/ | head -5
```

Mở `https://memory-saving-test1-fe.vucongtuanduong.dpdns.org` trên browser → đăng nhập → upload ảnh thật để kiểm tra rewrite/cookie/CORS/Web Crypto; mở `https://memory-saving-test1-api.../` để kiểm tra redirect sang FE; mở Grafana/ArgoCD qua Access để kiểm tra đăng nhập.

## 4. Vì sao chọn mô hình này

| Ưu | Nhược / đánh đổi |
| --- | --- |
| Không mở inbound port, không cần IP tĩnh — máy sau NAT/VM vẫn public được | **Tunnel là single point of failure**: cloudflared tắt/đứt mạng → Cloudflare trả **1033** dù cluster khoẻ; observability trong cluster không biết |
| Không cert, không Let's Encrypt, không cert-manager (~30–50 MiB tiết kiệm) | Cloudflare nằm trong trust boundary (edge đọc được traffic HTTPS trước khi vào cluster) — đánh đổi của reverse proxy managed |
| DDoS/WAF/Access của Cloudflare miễn phí | Debug nhiều tầng: 1033 (tunnel chưa nối), 502 (cloudflared không tới Traefik), 503 (Traefik không có Endpoint), 404 (Host mismatch), 524 (origin chậm) |
| 0 pod cloudflared trong cluster; bạn tự quản cloudflared trên host | Token tunnel phải giữ bí mật (không commit, không dán vào báo cáo/log); cloudflared không tự chạy lại sau reboot nếu bạn không đặt systemd/autostart |
| FE React trên Vercel CDN, 0 MiB RAM cluster; API/Grafana/ArgoCD đi chung Traefik theo Host | Nhiều hostname + nhiều Cloudflare Access policy cần quản lý; ArgoCD phải chạy insecure HTTP sau Traefik |

Quyết định chi tiết: [ADR 0009](adr/0009-cloudflare-tunnel.md), [ADR 0010](adr/0010-react-antd-vercel.md).

## 5. Bảo mật & vận hành

- Token tunnel do bạn giữ (file riêng ngoài repo hoặc chạy tay); repo không chứa token, không tạo Secret cho tunnel.
- Tunnel chỉ chuyển tiếp tới Traefik/cổng nội bộ; không expose `/internal/*` (chỉ ClusterIP), không expose catalog/worker/search-backup.
- **Cloudflare Access**:
  - **Bắt buộc** cho `memory-saving-test1-grafana...` và `memory-saving-test1-argocd...` (email OTP/Google/policy; tốt nhất giới hạn đúng email của bạn).
  - Với `memory-saving-test1-api...`: app có auth riêng (Argon2id + session cookie Secure) + rate limit login; có thể bật Access thêm. **Nếu bật Access cho host API**, phải tạo policy **bypass cho `/api/*`** để Vercel rewrite (server-side, không có cookie Access) đi qua; nếu không, FE sẽ nhận 302 về trang login Access. Gateway không còn phục vụ HTML/SSR nên không có trang nào cần Access bảo vệ thêm.
  - FE trên Vercel: bảo vệ bằng login của app; nếu muốn thêm Access cho domain FE thì phải proxy qua Cloudflare (Vercel custom domain DNS-only thường không đi qua Access) — không bắt buộc.
- **ArgoCD insecure**: `ARGOCD_SERVER_INSECURE=true` chỉ an toàn khi Traffic vào argocd-server chỉ qua Traefik/Cloudflare Access (không mở inbound port 80 ra Internet công khai; dùng firewall/cloud SG nếu cần). Port-forward dự phòng dùng HTTP `8080:80`, không còn HTTPS `8443:443`.
- **Grafana**: `GF_SERVER_ROOT_URL` là HTTPS public; mật khẩu admin lấy từ secret `grafana-admin` (đổi ngay sau khi đăng nhập); plugin logs tải từ internet lúc khởi động.
- App vẫn có auth riêng (Argon2id + session cookie Secure), rate limit login; nên bật WAF/rate limiting Cloudflare cho API host; chưa 2FA ở M1.
- Dữ liệu ảnh không qua Cloudflare (presigned URL trực tiếp Backblaze B2) trừ khi bạn bật proxy cho bucket — không khuyến nghị vì CORS/presigned cần truy cập trực tiếp endpoint S3.
- Frontend React là file tĩnh trên Vercel, không chứa secret; session chỉ nằm trong cookie `HttpOnly` do gateway set qua rewrite (first-party trên domain FE). Nếu dùng direct API mode, cookie là cross-site `SameSite=None` — đánh giá đổi bị Safari ITP/chặn cookie bên thứ ba; xem [frontend.md](frontend.md#7-chế-độ-direct-api-không-qua-vercel-rewrite).

## 6. Troubleshooting

| Triệu chứng | Nguyên nhân | Cách xử lý |
| --- | --- | --- |
| Cloudflare **1033** | cloudflared chưa chạy/chết/token sai | Chạy `cloudflared tunnel run --token <TOKEN>` foreground để xem log; kiểm tra token/tunnel trên Zero Trust dashboard |
| **502 Bad Gateway** | cloudflared sống nhưng không tới đích | `curl -H 'Host: memory-saving-test1-api.vucongtuanduong.dpdns.org' http://127.0.0.1:80/healthz`; `kubectl -n kube-system get svc traefik`; nếu cổng 80 không bind → NodePort/port-forward 30566 |
| **503 Service Unavailable** | Traefik không có Endpoint / pod chưa Ready | `kubectl -n kyuc get pods,endpoints`; `kubectl -n kyuc describe pod -l app.kubernetes.io/component=api`; kiểm tra `/readyz` |
| **404** | Host mismatch: public hostname ≠ `host` trong Ingress, hoặc Origin Host Header bị đổi | Sửa `host` trong ingress tương ứng khớp public hostname; giữ Origin Host Header mặc định |
| Vercel gọi API bị **302** về trang Cloudflare Access | Đang bật Access cho host API, rewrite từ Vercel bị chặn | Tạo Access bypass policy cho `/api/*` (hoặc chuyển direct API mode `VITE_API_BASE_URL` + `KYUC_FRONTEND_ORIGINS`) |
| Login trên FE xong vẫn ở form login | Rewrite không giữ `Set-Cookie`, cookie bị chặn, hoặc Access chặn `/api/*` | DevTools → Network kiểm tra `Set-Cookie` ở `/api/v1/auth/login`; kiểm tra Access bypass; thử direct API + `SameSite=None` |
| Truy cập `https://memory-saving-test1-api.../` không redirect sang FE | Thiếu/sai `KYUC_FRONTEND_URL` trong ConfigMap hoặc pod api chưa restart | Kiểm tra `KYUC_FRONTEND_URL=https://memory-saving-test1-fe...` trong ConfigMap; restart pod api sau khi đổi ConfigMap; `curl -sSI .../` phải trả 302 |
| Grafana trả 404/redirect sai host | Thiếu Ingress hoặc `GF_SERVER_ROOT_URL`/`GF_SERVER_DOMAIN` chưa khớp | Kiểm tra `deploy/k8s/observability/grafana/ingress.yaml` + deployment env; `kubectl -n observability get ingress` |
| ArgoCD trả 502/308 về HTTPS | Chưa đặt `ARGOCD_SERVER_INSECURE=true` hoặc Ingress trỏ port 443 | Chạy lại `deploy/argocd/install.sh` (tự set env + apply ingress); Ingress phải trỏ `argocd-server` port 80 |
| ArgoCD UI lỗi đăng nhập/API qua Access | Cloudflare Access chưa có cookie hoặc CLI thiếu service token | Mở UI trên browser qua Access; CLI/API dùng Access service token hoặc port-forward `svc/argocd-server 8080:80` |
| Upload lỗi CORS | Thiếu origin trong CORS bucket | Thêm `https://memory-saving-test1-fe...`, `http://localhost:5173` (và preview domain nếu cần) vào CORS B2; kiểm tra preflight bằng `curl -X OPTIONS` (runbook mục 3) |
| **524** | Origin chậm >100s | Xem log pod, Neon cold start; tunnel không phải nguyên nhân trực tiếp |
