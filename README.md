# Xray Connect для YaJarvis / for YaJarvis

**Экспериментальная сборка.** Автономный клиент VLESS на Станции. Работает локально, компьютер, телефон и отдельный сервер-посредник ему не нужны. Не замена интернет-соединению: если домашний Wi-Fi или сам провайдер недоступен, плагин это не исправит. Официальный VPN YaJarvis остаётся на месте и выбирает сервисы.

1. Сделайте локальную резервную копию настроек YaJarvis. Запишите прежний активный профиль VPN. Не публикуйте бэкап, подписку или локальную ссылку; защищайте веб-панель паролем, открывайте её только в своей доверенной сети. HTTP не скрывает секреты от наблюдателя в сети.
2. Скачайте ZIP для архитектуры самой колонки (`arm64` для `aarch64`, `armv7` для `armv7l`). В панели YaJarvis выберите ручную установку плагина из ZIP. Не заменяйте официальный VPN. Включите **Xray Connect**.
3. **Импорт VLESS / подписки** → стандартная ссылка `vless://…` или публичная HTTPS-подписка. Ввод замаскирован. Из подписки выберите транспорт и узел. Для одной строки импорт автоматический. Поддерживаются открытые текстовые списки VLESS и обычные Base64-списки. Из подписки сохраняется только выбранный узел. Автообновления и автопереключения между провайдерами нет. Если настройки у провайдера изменятся, повторите импорт. Подписки только для фирменного приложения (например, заглушки `0.0.0.0`) отклоняются: нужен официальный экспорт для стороннего клиента. Плагин не передаёт HWID и не подделывает приложение. Импорт Ядром панели ограничен 1024 байтами на ввод: для длинной строки используйте экспорт в виде HTTPS-подписки.
4. **Локальная ссылка** → скопируйте SOCKS5-ссылку в официальный VPN (профили → добавить вручную). В ней одноразово сгенерированный пароль, действующий до удаления профиля. Выберите новый профиль и назначьте только нужные сервисы (например, Gemini и YouTube); Алису/Яндекс оставьте напрямую, если вам так нужно. Не меняйте роутер или ПК. Отключите автоматическую замену этого локального профиля другим, если для выбранного сервиса недопустима смена маршрута.
5. Кнопка **Статус** подтверждает только состояние слушателя. В штатном VPN запустите проверку каждого сервиса, затем задайте голосовой вопрос и проверьте воспроизведение YouTube. Выключите ПК, повторите. Руководствуйтесь именно этими результатами, а не только пингом узла. Проверка повторного подключения после перезапуска колонки обязательна перед публикацией. Не прерывайте работающую колонку без необходимости.
6. Откат: в штатном VPN сначала выберите старый профиль/назначения, проверьте связь. В Xray Connect нажмите **Остановить** (запоминается после перезагрузки), затем при желании **Удалить профиль** и отключите/удалите плагин. Удалите старую локальную SOCKS5-ссылку в штатном VPN. До смены профиля остановка обрывает подключённые к нему сервисы; плагин не умеет тайно переводить их напрямую.

### Ограничения

- Клиент под Linux, ARM64/ARMv7, API 1. Один процесс, статически скомпилированный upstream Xray. Стандартные URI: TCP, WebSocket, gRPC, XHTTP с TLS/REALITY, обычный VLESS `encryption=none`. Специфические расширения, произвольные JSON-конфиги, нестандартные headers, специальные настройки XHTTP, ослабленная проверка сертификатов, локальные или неподдерживаемые узлы отклоняются. Не обещает поддержку каждого варианта ссылки/подписки. Используется первый публичный IPv4 или IPv6, если IPv4 нет; при смене IP перезапустите плагин.
- Локальный SOCKS5 слушает только `127.0.0.1:25346`, требует пароль; TCP CONNECT, без UDP, TUN, системных маршрутов и фонового обновления. Профиль хранится в рабочем каталоге плагина с правами `0600`; это не шифрование. Не отправляйте файлы данных и бэкапы другим. Программа не меняет чужие VPN-профили. Кнопка получения ссылки показывает только локальный пароль, а не VLESS-ключ.
- Если ядро сообщает менее 42 МиБ доступной памяти, плагин отказывается включать туннель. При двух подряд замерах ниже 16 МиБ он останавливает его. Это не абсолютный предел RSS и не защита от OOM. Измерьте фактическую память под одновременной нагрузкой Gemini и YouTube на конкретной модели. Встроенный лимит Go 32 МиБ является мягким. Проверьте свободное место перед установкой/обновлением (ZIP и распакованный бинарник могут временно существовать вместе).

### English quick start

Back up your current configuration and note the active stock VPN profile. Install the ZIP matching your **speaker** architecture. In Xray Connect choose **Импорт VLESS / подписки** and paste your provider's authorized VLESS link or public HTTPS subscription (not an app-exclusive subscription). Choose the node, then use **Локальная ссылка** to copy the authenticated loopback SOCKS5 URL into the stock VPN plugin. Assign selected services only. Test a real voice question and media playback with the PC off; the bridge does not change traffic for other devices. The tool does not promise lower latency or handle a Wi-Fi outage. To undo, switch the stock plugin back to the original profile first, stop Xray Connect, then delete the local profile and plugin if desired. Keep all URLs, local profiles and backups private.

### Build and verification

Use Go 1.26.12, Python 3 and the pinned module/checksum files. `./build.sh` runs local tests, builds static binaries and produces deterministic ZIPs in `dist`. `go test -v ./...` uses synthetic keys and local endpoints; no real user profile is included or required. A passing test is not a test of a particular ISP. Upstream: [Xray-core source v1.260327.0](https://github.com/XTLS/Xray-core/tree/v1.260327.0), [YaJarvis](https://github.com/newfpv/YaJarvis). Original code: MIT; upstream code retains its license. Module source and notices are produced by `package.py`; distribute `corresponding-source.tar.gz` alongside binaries and `SHA256SUMS`. Do not distribute any speaker data directory. This is an independent community plugin, not an official YaJarvis or XTLS release.

### Права и сохранение / Permissions and persistence

Манифест запрашивает только `network` и `storage`. Нет `commands`, обработчика аудио, событий диалога, shell или управления чужими плагинами. Native-код сам открывает сокеты и файлы: эти декларации информируют пользователя, но не являются песочницей. Данные находятся в `data/profile.json` внутри собственного каталога плагина (0600); ключи JSON `vless` и `password` распознаются редактором секретов резервной копии YaJarvis. Обычный рестарт процесса и отключение не удаляют данные; обновляющий установщик YaJarvis переносит каталог `data`. Удаление плагина может очистить его данные. Эту семантику сверили с исходниками YaJarvis, но поведение каждой версии прошивки подтверждайте на устройстве. Никогда не распространяйте бэкап с ключами.

Only network and plugin-local storage are declared. There are no voice commands, dialogue events or microphone permissions. Native executables are not sandboxed by these declarations. Normal restart/disable keeps the profile; YaJarvis updates preserve the plugin data directory by design. Uninstall may remove it.

Runtime verification on a Linux build host: `CGO_ENABLED=0 go build -buildvcs=false -o /tmp/xray-connect .` then `python3 smoke_process.py /tmp/xray-connect`. Uses a temporary private directory, synthetic profile without actual external requests, and local TCP port 25346, which must be free. It exercises framed API startup/import, no-auth refusal, local status and URL, restart, persistent stop, removal, local file fields and clean stdout/stderr.

### 0.1.2: REALITY ML-KEM compatibility

Поддержан hint `support-x25519mlkem768=true` от 3x-ui для REALITY. Он принимается только если выбранный upstream Xray/uTLS fingerprint действительно предлагает гибридный X25519MLKEM768 в TLS SupportedGroups **и** KeyShare. Firefox148 (Firefox Auto) и Chrome133 проверяются по исходникам, fingerprint не подменяется. Значение `false` и несовместимые fingerprint отклоняются: отдельного переключателя в Xray нет. Это подтверждает предложение гибридного обмена, но окончательный выбор группы делает удалённый сервер.


## Releases and source

Release assets include the complete vendored corresponding-source archive. For an offline build, extract that archive and run `./build.sh` with Go 1.26.12 and Python 3; for a small repository checkout, dependency retrieval is needed once if vendor is not present. See RELEASE-NOTES.md for verified test scope and SECURITY.md before reporting issues.

## Physical device validation / Проверка на колонке

**Beta 0.1.2:** Tested on Yandex Station Lite 2 (ARM64), YaJarvis 0.11.9. VLESS gRPC + REALITY connected through a local authenticated SOCKS5 bridge; the built-in VPN service probes for Gemini and YouTube succeeded. The bridge retained the profile and credentials through disable/enable and a full software reboot, starting automatically. Long-duration reliability, unplugging power, ARMv7 hardware, and other providers remain unverified. Network latency is not guaranteed.

**Бета 0.1.2:** Проверено на Яндекс Станции Лайт 2 (ARM64), YaJarvis 0.11.9. gRPC + REALITY работает через локальный SOCKS5; проверки Gemini и YouTube прошли. После полного программного перезапуска колонки мост запускается сам, профиль сохраняется. Длительная нагрузка, отключение питания, ARMv7 на реальном железе и другие провайдеры пока не проверены. Скорость зависит от сети и сервера.
