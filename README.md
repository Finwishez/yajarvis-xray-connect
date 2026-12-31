# YaJarvis Xray VPN

**VLESS / REALITY для Яндекс Станции с YaJarvis. Резервные узлы и восстановление связи без ПК.**

**VLESS / REALITY for speakers running YaJarvis. Automatic reserve selection and network recovery, no PC required.**

Если один проверенный VPN-узел перестаёт отвечать, плагин проверяет резервы и может переключиться на рабочий. Вы сами выбираете, какие сервисы используют VPN, например Gemini и YouTube.

If an approved VPN node stops responding, the plugin checks reserves and can switch to a working route. Choose the services that use it, such as Gemini and YouTube.

[Установка](#установка-и-использование) · [English quick start](#english-quick-start) · [Что нового / Changelog](CHANGELOG.md) · [Проверки / QA](BETA-QA.md) · [Безопасность / Security](SECURITY.md)

**v0.2.6-beta** · YaJarvis core ≥ 0.11.5 · Linux ARM64 / ARMv7 · MIT (third-party components have their own licenses)

![Actual YaJarvis Xray VPN 0.2.6-beta settings (cropped, no user data)](docs/plugin-panel.png)

## Возможности / Features

| Что умеет | What it does |
|---|---|
| Автономная работа на колонке с YaJarvis | Runs on the speaker; no PC or intermediate server required |
| Импорт VLESS и разрешённых HTTPS-подписок, до 4 источников | VLESS and authorized HTTPS subscriptions; up to four sources |
| Выбор и пинг узлов, проверка Gemini и YouTube через туннель | Node selection, TCP ping and service HTTPS checks through the tunnel |
| Автопереключение между допущенными узлами с учётом задержки | Latency-aware failover between individually approved nodes |
| Восстановление маршрута после возвращения сети | Requalifies the route when local network connectivity returns |
| Не меняет системные маршруты и VPN других устройств | Leaves system routes and other devices' VPN settings unchanged |

**Важно / Important:** это сторонний бета-плагин. Штатный VPN YaJarvis должен оставаться установленным: он направляет выбранные сервисы через локальный защищённый SOCKS5. Нужна собственная или разрешённая провайдером VLESS-конфигурация; подписка не входит в комплект. Плагин не восстанавливает сам Wi-Fi, не переносит оборванную сессию и не гарантирует доступ к аккаунту или скорость.

This is an independent community beta. Keep the stock YaJarvis VPN installed: it directs selected services through the plugin's authenticated local SOCKS5 bridge. Supply your own or provider-authorized VLESS configuration; no VPN subscription is included. The plugin cannot repair Wi-Fi itself, migrate an interrupted session, or guarantee access or latency.

## Установка и использование
1. Сохраните локальный бэкап, проверьте свободные RAM и место. Выберите ZIP в [Releases](https://github.com/Finwishez/yajarvis-xray-connect/releases) для архитектуры колонки (ARM64 / ARMv7), сверьте SHA256. Установите через Каталог → Плагин из файла. Не удаляйте штатный VPN.
2. Импортируйте разрешённую стандартную HTTPS-подписку или VLESS. До четырёх источников по 128 валидных узлов. «Импорт HTTPS с HWID» — отдельное согласие на регистрацию настоящей новой установки, возможно занятие слота. Поставщик должен разрешать сторонние клиенты; подмена приложения/HWID отсутствует.
3. «Локальная ссылка» → единожды добавьте показанный SOCKS5-профиль в штатный VPN. Назначьте нужные сервисы, например Gemini и YouTube. Остальные не меняются.
4. «Выбрать приоритетный узел» → дождитесь активности. Запустите **штатную авторизованную проверку Gemini и YouTube**, затем проверьте голосовой запрос/воспроизведение. Внутренний HTTPS без API-ключа не проверяет аккаунт или регион.
5. Если оба сервиса работают, «Автопереключение» → «Подтвердить текущий узел после проверки Gemini/YouTube» → подтвердите конкретный ID. Повторите для резервов. «Авто: только подтверждённые сервисами» выбирает быстрейший допущенный узел по свежей HTTPS-задержке; обычная попытка занимает до двух секунд; при исчерпании быстрых проверок по сетевой причине возможна одна ограниченная дополнительная проверка до 4,5 секунд. Нет допущенного работающего узла — новые соединения закрыты. Если реальный тест перестал работать, отклоните текущий узел через то же меню. Допуск не переносится на новый VLESS или целую подписку.
6. TCP-пинг не доказывает доступность туннеля. Пинг сервисов/Статус диагностики показывает HTTP и классификацию ответа; 403 keyless допустим только в узко определённой форме и не доказывает авторизацию. Переключение действует для новых подключений, существующие Live/WebSocket-сессии не переносятся.

Откат: в штатном VPN сначала выберите прежний профиль, проверьте связь, затем остановите YaJarvis Xray VPN (ранее Xray Connect). Старое хранилище 0.1.2 сохраняется. Удаление плагина может очистить его данные. Никогда не распространяйте полный бэкап или локальную ссылку.

## English quick start
Back up your settings, verify free memory/disk and SHA256, then install the ZIP from [Releases](https://github.com/Finwishez/yajarvis-xray-connect/releases) matching the **speaker** architecture. Import an authorized standard VLESS URI or HTTPS subscription; HWID enrollment is separately opt-in and may consume a device slot. The installation generates its own stable ID, never impersonates another client or device. Add the generated authenticated loopback SOCKS5 URL to the stock YaJarvis VPN once, assigning only the selected services.

Manually select a node and verify the actual authenticated Gemini and YouTube tests in the stock panel. Under **Автопереключение** (auto switching), choose **Подтвердить текущий узел после проверки Gemini/YouTube** (approve current node after service tests) and confirm its displayed ID. Repeat for backups, then choose **Авто: только подтверждённые сервисами** (automatic, approved nodes only). Only individually operator-attested VLESS IDs may be activated automatically; a fresh 2/2 HTTPS check is still required: 2s fast path, with an optional bounded 4.5s recovery check on an approved node. The plugin does not obtain API keys or prove account or region availability. Reject an unsuccessful current node in the same menu. No eligible healthy route means new connections fail closed; an existing Live/WebSocket session is not migrated. Automatic mode cannot repair a Wi-Fi outage.

To roll back, first restore the prior stock VPN profile and test it, then stop or remove YaJarvis Xray VPN (formerly Xray Connect). Existing 0.1.2 data is left in place for rollback; uninstall may remove plugin data.

## Technical / security
- Native Linux ARM64/ARMv7 API1 plugin. Standalone upstream Xray-core pinned by Go modules/checksums. VLESS TCP, gRPC, WebSocket, XHTTP, standard TLS/REALITY, supported ML-KEM client fingerprint hint. Unsupported parameters, invalid placeholders and app-exclusive formats are rejected.
- Loopback TCP SOCKS5 127.0.0.1:25346 requires a generated password; probe ports 25347–25354 use a separate random password. No UDP, direct fallback, TUN or system routing. No telemetry.
- Four sources, 128 eligible stored nodes each, at most eight active candidates; updates every six hours and on demand, old valid entries retained if refresh fails. TCP probes bounded to two workers; HTTPS checks run through the candidate, no direct fallback or replay. Local IPv4 loss closes new data connections; recovery re-resolves peers and requalifies the route. Healthy route changes require substantial persistent advantage/hold-down.
- Network/storage are declared permissions, not an OS sandbox. Local pool and device identity are private 0600 files, not encrypted. Never publish them, passwords, VLESS links or subscription URLs. Use panel on trusted LAN; HTTP does not protect secrets from local observers.
- RAM guard refuses startup below 42 MiB available and stops after two consecutive low-memory samples below 16 MiB. This is not a hard RSS cap. Verify actual resources and network on each speaker.
- Operator approvals and rejected IDs persist; prior keyless-only results are not migrated to approvals. Old manual preference is preserved; old automatic mode without approvals fails closed.
- Status replies obey the 500-character core limit. Diagnostics paginated; never records raw response bodies or API keys. Physical ARM64 validation (2026-12-30): installed 0.2.4-beta on a YaJarvis speaker; two distinct authorized providers passed the stock VPN service checks for Gemini and YouTube, individually and after strict automatic selection. Both exact nodes were admitted; automatic mode reported two admitted nodes. Prolonged stress, full power-cycle, actual provider outage and ARMv7 hardware tests remain unverified.

## 0.2.6-beta — Выбор резерва и задержка / Standby rotation and probe timing
- RU: Даже при восьми загруженных узлах в устойчивой сети все допущенные резервы теперь регулярно получают замер. При исправном текущем узле переход требует трёх последовательных существенных выигрышей по HTTPS относительно этого же узла и выдержки не менее пяти минут после предыдущей смены; при отказе не нужно ждать три пробы. Быстрая попытка по-прежнему ограничена двумя секундами на весь путь, но этап TLS больше не обрывается преждевременно на 1,5 с. Ожидание дедлайна в диагностике больше не выводится как «0 мс».
- EN: Even with eight loaded candidates, every eligible reserve is revisited on a stable connection. A healthy route is replaced only after the same challenger wins three consecutive HTTPS comparisons against it by a material margin and the five-minute hold expires. Failure recovery need not wait for three samples. The fast attempt still has a single two-second end-to-end ceiling; the TLS stage is no longer cut short at 1.5s. Missing replies at the deadline now show the elapsed wait instead of a misleading zero.
- TCP — до узла, HTTPS — через туннель до сервисов. Это разные замеры; ни один не равен времени голосового ответа. Ограниченная проверка ARM64 на реальной колонке прошла; отказ провайдера и физический ARMv7 не проверены. A limited ARM64 device check passed; real outage recovery and ARMv7 hardware remain unverified.

## Проверено / Tested on real hardware

31 декабря 2026 г., Яндекс Станция Лайт 2 с YaJarvis: установлена предварительная сборка 0.2.6-beta. Активный gRPC-маршрут прошёл штатные проверки Gemini (670 мс) и YouTube (298 мс). В пуле 21 сохранённый узел, 2 индивидуально допущены; включён автоматический режим. Внутренний замер одного резервного маршрута показал Gemini 1132 мс и таймаут YouTube 2001 мс. Это разовые наблюдения, не обещание скорости. Аварию провайдера не имитировали.

On December 31, 2026, the initial 0.2.6-beta build was installed on a Station Lite 2 with YaJarvis. The active gRPC route passed stock Gemini (670 ms) and YouTube (298 ms) checks. Automatic mode was enabled, with 21 stored and two individually approved nodes. An internal observation of a reserve returned Gemini 1132 ms and a YouTube timeout at 2001 ms. This is a limited device snapshot, not an outage simulation or a speed guarantee.

The final renamed package contains byte-identical tested binaries. Its catalog display name changes, but the ID `xray-connect`, runtime/storage format, permissions, routing and approval rules remain unchanged. See [Beta QA](BETA-QA.md) for all 43 synthetic tests and limitations.

## 0.2.5-beta — Network recovery / Восстановление сети
- RU: обычная HTTPS-проверка ≤2 с. После неудачных быстрых проверок при сетевом сбое допущенный кандидат может получить одну повторную проверку до 4,5 с; не чаще одной за 10 с. Новому маршруту необходим результат 2/2. Недавно успешно проверенный текущий узел при двойном таймауте сохраняется лишь на ограниченное время проверки резерва/восстановления. Явный отказ или ошибка проверки сертификата закрывают маршрут. После успешной медленной проверки планировщик не запускает сразу повторную проверку с более коротким таймаутом.
- EN: the standard probe remains ≤2s. If fast checks fail due to transport/timeout, one operator-approved candidate gets a bounded 4.5s recheck, rate-limited to once per 10s. New routes still need fresh 2/2 proof. A double timeout does not immediately interrupt a recently healthy approved route while checking a reserve/recovery; explicit refusals and certificate errors close it. A just-requalified slow route is not immediately invalidated by a duplicate fast wake.
- RU/EN: новый локальный IPv4 после обрыва требует сброса старых результатов, повторного разрешения адресов узлов и проверки; перестроение ограничено одним за 10 с / IPv4 recovery clears stale health state, re-resolves peers and requalifies the route; rebuilds limited to once per 10s. No direct fallback. Existing sessions cannot migrate; operator approval never extends to other IDs.
- Обновление / Upgrade: same plugin ID, storage schema, permissions and architecture. Keep a private local backup and install over existing Xray Connect / YaJarvis Xray VPN without clearing data. Downgrade to the previous same-architecture release if needed. Не удаляйте данные перед обновлением.
- Tests: see RELEASE-NOTES.md. No claim of guaranteed latency, continuous availability or verified account access.

## Build
Go 1.26.12, Python 3, pinned go.mod/go.sum. Run `./build.sh` (downloads vendor dependencies if missing; subsequent builds work offline). It runs synthetic tests and generates architecture ZIPs, SHA256SUMS and full corresponding source in dist. Never include a real user profile. Distribute the complete corresponding-source archive alongside binaries as required by upstream licenses. Community code MIT; linked third-party components retain their licenses. See THIRD-PARTY-NOTICES.txt and SECURITY.md.
