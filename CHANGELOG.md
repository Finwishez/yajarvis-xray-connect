# Changelog / Изменения

## 0.2.6-beta
- RU: Даже при восьми загруженных узлах в устойчивой сети все допущенные резервы теперь регулярно получают замер. При исправном текущем узле переход требует трёх последовательных существенных выигрышей по HTTPS относительно этого же узла и выдержки не менее пяти минут после предыдущей смены; при отказе не нужно ждать три пробы. Быстрая попытка по-прежнему ограничена двумя секундами на весь путь, но этап TLS больше не обрывается преждевременно на 1,5 с. Ожидание дедлайна в диагностике больше не выводится как «0 мс».
- EN: Even with eight loaded candidates, every eligible reserve is revisited on a stable connection. A healthy route is replaced only after the same challenger wins three consecutive HTTPS comparisons against it by a material margin and the five-minute hold expires. Failure recovery need not wait for three samples. The fast attempt still has a single two-second end-to-end ceiling; the TLS stage is no longer cut short at 1.5s. Missing replies at the deadline now show the elapsed wait instead of a misleading zero.
- RU: Новое имя в каталоге YaJarvis Xray VPN; прежний ID, формат данных, права и правила маршрутизации сохранены. EN: New catalog display name; existing plugin ID, data, permissions and routing rules preserved.
- No automatic trust, new protocol, data migration, permission or direct fallback. Limited device smoke check passed; real outage recovery and ARMv7 hardware remain unverified.

## 0.2.5-beta
- RU: Двухсекундный быстрый путь сохранён; расширенная проба до 4,5 с для подтверждённого кандидата при временном сбое; лимит одной пробы за 10 с, без прямого fallback. Потеря IPv4 закрывает выход, возврат сети сбрасывает старые проверки и запускает повторное разрешение адресов. Ошибка TLS-сертификата и явный отказ не маскируются. Устранено прерывание только что восстановленного медленного маршрута повторным быстрым замером.
- EN: Preserve the 2s fast path; bounded 4.5s recovery check for an approved node on transient failure, at most once per 10s, no direct fallback. Local IPv4 loss closes the data path; reconnect clears stale checks, re-resolves endpoints and requalifies. Certificate errors and explicit refusals are not treated as temporary latency. Prevent immediate re-invalidation of a just-recovered slow route.
- Limitation / Ограничение: unchanged operator approval and keyless HTTPS rules; no proof of account access, no migration of an existing interrupted session.

## 0.2.4-beta
- RU: Автоматический выбор только индивидуально допущенных оператором VLESS-узлов. Подтверждение после штатной проверки Gemini/YouTube и отклонение точного ID. Сохранение после перезапуска, запрет переноса доверия на новый конфиг. Исправлен лимит сообщений 500 символов; диагностика по страницам.
- EN: Automatic mode uses only individual operator-attested VLESS IDs, approved after actual service tests. Reject exact IDs, persist approvals, never inherit trust for changed configs. Fix 500-character card limit; paginate diagnostics.
- Limitation / Ограничение: keyless HTTPS proves endpoint reachability, not account/region access. Automatic mode is not credentialed service verification.

## 0.2.3-beta
- RU: Исправлена классификация ожидаемой структурированной ошибки Gemini без ключа; YouTube 204 с ограниченным 200 homepage fallback. Раздельные коды/задержки.
- EN: Narrow Gemini keyless structured response classification, YouTube 204 with bounded validated homepage fallback, independent redacted service diagnostics.

## 0.2.2-beta
- RU: Быстрый отбор и HTTPS-проверка с 2с дедлайном на кандидата, секреты не передаются, отказ закрывает маршрут, устойчивость к дребезгу.
- EN: Bounded ranking and two-second health attempts, no direct fallback, fail closed, hysteresis.

## 0.2.1-beta
- RU: Пинг всех узлов, пагинация, ручной приоритет и диагностика сервисов.
- EN: Per-node TCP checks, pagination, manual preference, service diagnostics.

## 0.2.0-beta
- RU: Несколько подписок, обновление, до 8 активных кандидатов, стандартный opt-in HWID для собственной установки, стабильный SOCKS5.
- EN: Multiple subscriptions and refresh, up to 8 loaded candidates, explicit standard HWID enrollment for this installation, stable SOCKS5.

## 0.1.2
- Native standalone bridge, four VLESS/REALITY transports and supported hybrid ML-KEM fingerprint hint.
