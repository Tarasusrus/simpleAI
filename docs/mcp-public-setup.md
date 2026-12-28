# Как открыть вход simpleAI для ChatGPT

ChatGPT подключается к серверу только через обычный порт 443. Если он занят, постоянный адрес даёт Tailscale Funnel: домен и открытые порты не нужны.

1. Установи Tailscale из официального пакета и войди:

   ```sh
   sudo tailscale up --hostname=simpleai --accept-dns=false --accept-routes=false --netfilter-mode=off
   ```

2. Собери утилиту логинов и создай по логину на человека. Пароль показывается один раз. Логины бери неочевидные: зная логин, посторонний может неверными паролями временно мешать входу.

   ```sh
   go build -o bin/mcp-access ./cmd/mcp-access
   export MCP_PUBLIC_DIR=/home/deploy/simpleAI/data/mcp-public
   bin/mcp-access add ЛОГИН
   ```

3. Скопируй `deploy/mcp-public.conf.example` в `/etc/systemd/system/simpleai.service.d/mcp-public.conf`, впиши адрес сервера вида `https://mcp.example.ts.net` и перезапусти службу:

   ```sh
   sudo systemctl daemon-reload
   sudo systemctl restart simpleai
   ```

4. Открой адрес наружу. Порт 8080 наружу не открывай: на нём нет входа.

   ```sh
   sudo tailscale funnel --bg 8091
   ```

5. Проверь снаружи: `POST https://mcp.example.ts.net/mcp` без входа должен вернуть `401`, а `/sse` — `404`.

Отключить человека: `bin/mcp-access revoke ЛОГИН`. Закрыть адрес: `sudo tailscale funnel --https=443 off`.
