# Xray Connect 0.2.4-beta

Experimental pre-release / экспериментальная beta. Major additions since 0.1.2: multiple subscriptions, own-device opt-in HWID enrollment, bounded diagnostics, operator-confirmed automatic failover. See CHANGELOG.md and README.md. Native ARM64/ARMv7 packages, same loopback SOCKS5 port and password migration; stock VPN remains responsible for service selection.

Важно: автоматически допускаются только конкретные узлы, вручную подтверждённые после штатной проверки Gemini и YouTube. Внутренний HTTPS без ключа не доказывает регион или аккаунт. Если все допущенные узлы недоступны, новые соединения закрываются. Не переключает системные маршруты и не обходит ограничения подписки. Старый keyless-кэш не является подтверждением.

**Verification:** full synthetic Go test suite passed, including transport/REALITY, strict ID allowlist, failover, all-down fail closed, stale attestation rejection, persistence/migration and UI length. Physical ARM64 validation (2026-12-30): installed 0.2.4-beta on a YaJarvis speaker; two distinct authorized providers passed the stock VPN service checks for Gemini and YouTube, individually and after strict automatic selection. Both exact nodes were admitted; automatic mode reported two admitted nodes. Prolonged stress, full power-cycle, actual provider outage and ARMv7 hardware tests remain unverified. Do not promise guaranteed latency or service availability.

Release assets use official YaJarvis naming: jarvis-plugin-arm64.zip, jarvis-plugin-armv7.zip, corresponding-source.tar.gz, SHA256SUMS. Verify SHA256 and distribute source archive with binaries. This is a community plugin, not official YaJarvis/XTLS.
