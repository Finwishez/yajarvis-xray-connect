# Xray Connect for YaJarvis / для YaJarvis

**0.2.4-beta — experimental community release, not an official YaJarvis/XTLS product.**

Автономный VLESS-клиент для Linux-колонки на YaJarvis, с одним Xray-core и защищённым локальным SOCKS5. Компьютер и отдельный сервер-посредник не нужны. Не меняет системные маршруты, firewall, настройки роутера или VPN других устройств. Штатный VPN YaJarvis остаётся установлен и назначает выбранные сервисы.

## Установка и использование
1. Сохраните локальный бэкап, проверьте свободные RAM и место. Скачайте ZIP для архитектуры колонки (ARM64 / ARMv7), сверьте SHA256. Установите через Каталог → Плагин из файла. Не удаляйте штатный VPN.
2. Импортируйте разрешённую стандартную HTTPS-подписку или VLESS. До четырёх источников по 128 валидных узлов. «Импорт HTTPS с HWID» — отдельное согласие на регистрацию настоящей новой установки, возможно занятие слота. Поставщик должен разрешать сторонние клиенты; подмена приложения/HWID отсутствует.
3. «Локальная ссылка» → единожды добавьте показанный SOCKS5-профиль в штатный VPN. Назначьте нужные сервисы, например Gemini и YouTube. Остальные не меняются.
4. «Выбрать приоритетный узел» → дождитесь активности. Запустите **штатную авторизованную проверку Gemini и YouTube**, затем проверьте голосовой запрос/воспроизведение. Внутренний HTTPS без API-ключа не проверяет аккаунт или регион.
5. Если оба сервиса работают, «Автопереключение» → «Подтвердить текущий узел после проверки Gemini/YouTube» → подтвердите конкретный ID. Повторите для резервов. «Авто: только подтверждённые сервисами» выбирает быстрейший допущенный узел по свежей HTTPS-задержке; на каждый кандидат до двух секунд после обнаружения отказа. Нет допущенного работающего узла — новые соединения закрыты. Если реальный тест перестал работать, отклоните текущий узел через то же меню. Допуск не переносится на новый VLESS или целую подписку.
6. TCP-пинг не доказывает доступность туннеля. Пинг сервисов/Статус диагностики показывает HTTP и классификацию ответа; 403 keyless допустим только в узко определённой форме и не доказывает авторизацию. Переключение действует для новых подключений, существующие Live/WebSocket-сессии не переносятся.

Откат: в штатном VPN сначала выберите прежний профиль, проверьте связь, затем остановите Xray Connect. Старое хранилище 0.1.2 сохраняется. Удаление плагина может очистить его данные. Никогда не распространяйте полный бэкап или локальную ссылку.

## English quick start
Back up your settings, verify free memory/disk and SHA256, then install the ZIP matching the **speaker** architecture. Import an authorized standard VLESS URI or HTTPS subscription; HWID enrollment is separately opt-in and may consume a device slot. The installation generates its own stable ID, never impersonates another client or device. Add the generated authenticated loopback SOCKS5 URL to the stock YaJarvis VPN once, assigning only the selected services.

Manually select a node and verify the actual authenticated Gemini and YouTube tests in the stock panel. Under **Автопереключение** (auto switching), choose **Подтвердить текущий узел после проверки Gemini/YouTube** (approve current node after service tests) and confirm its displayed ID. Repeat for backups, then choose **Авто: только подтверждённые сервисами** (automatic, approved nodes only). Only individually operator-attested VLESS IDs may be activated automatically; each attempt still needs a fresh two-second HTTPS check. The plugin does not obtain API keys or prove account or region availability. Reject an unsuccessful current node in the same menu. No eligible healthy route means new connections fail closed; an existing Live/WebSocket session is not migrated. Automatic mode cannot repair a Wi-Fi outage.

To roll back, first restore the prior stock VPN profile and test it, then stop or remove Xray Connect. Existing 0.1.2 data is left in place for rollback; uninstall may remove plugin data.

## Technical / security
- Native Linux ARM64/ARMv7 API1 plugin. Standalone upstream Xray-core pinned by Go modules/checksums. VLESS TCP, gRPC, WebSocket, XHTTP, standard TLS/REALITY, supported ML-KEM client fingerprint hint. Unsupported parameters, invalid placeholders and app-exclusive formats are rejected.
- Loopback TCP SOCKS5 127.0.0.1:25346 requires a generated password; probe ports 25347–25354 use a separate random password. No UDP, direct fallback, TUN or system routing. No telemetry.
- Four sources, 128 eligible stored nodes each, at most eight active candidates; updates every six hours and on demand, old valid entries retained if refresh fails. TCP probes bounded to two workers; HTTPS checks run through the candidate, no direct fallback or replay. No-IPv4 pauses switching. Healthy route changes require substantial persistent advantage/hold-down.
- Network/storage are declared permissions, not an OS sandbox. Local pool and device identity are private 0600 files, not encrypted. Never publish them, passwords, VLESS links or subscription URLs. Use panel on trusted LAN; HTTP does not protect secrets from local observers.
- RAM guard refuses startup below 42 MiB available and stops after two consecutive low-memory samples below 16 MiB. This is not a hard RSS cap. Verify actual resources and network on each speaker.
- Operator approvals and rejected IDs persist; prior keyless-only results are not migrated to approvals. Old manual preference is preserved; old automatic mode without approvals fails closed.
- Status replies obey the 500-character core limit. Diagnostics paginated; never records raw response bodies or API keys. Physical ARM64 validation (2026-12-30): installed 0.2.4-beta on a YaJarvis speaker; two distinct authorized providers passed the stock VPN service checks for Gemini and YouTube, individually and after strict automatic selection. Both exact nodes were admitted; automatic mode reported two admitted nodes. Prolonged stress, full power-cycle, actual provider outage and ARMv7 hardware tests remain unverified.

## Build
Go 1.26.12, Python 3, pinned go.mod/go.sum. Run `./build.sh` (downloads vendor dependencies if missing; subsequent builds work offline). It runs synthetic tests and generates architecture ZIPs, SHA256SUMS and full corresponding source in dist. Never include a real user profile. Distribute the complete corresponding-source archive alongside binaries as required by upstream licenses. Community code MIT; linked third-party components retain their licenses. See THIRD-PARTY-NOTICES.txt and SECURITY.md.
