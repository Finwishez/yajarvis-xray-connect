# Beta QA
Synthetic test suite passes: VLESS TCP/gRPC/WebSocket/XHTTP, hybrid REALITY hint and transport roundtrip, bounded subscription parse and HWID consent semantics, stable authenticated loopback, no direct fallback, migration, cancellation, node ranking and two-second deadline, strict exact-ID allowlist and reserve failover, no route with all candidates down, stale attestation rejection and persistence, Unicode 500-character card cap and paginated diagnostics. Synthetic tests include an exact observed keyless API error shape and reject altered fields/region failures. Keyless is not credentialed verification.
Physical ARM64 validation (2026-12-30): installed 0.2.4-beta on a YaJarvis speaker; two distinct authorized providers passed the stock VPN service checks for Gemini and YouTube, individually and after strict automatic selection. Both exact nodes were admitted; automatic mode reported two admitted nodes. Prolonged stress, full power-cycle, actual provider outage and ARMv7 hardware tests remain unverified. No real subscription, device ID, user credential or private endpoint is present.

## 0.2.5-beta
40/40 Go tests passed, including memory test and actual delayed loopback HTTPS: 2150ms response misses the fast budget but succeeds within the 4500ms recovery budget. Strict rejection of untrusted certificates, explicit refusal, unapproved and partially validated nodes; bounded rotation, stop cancellation, fresh state and engine restart on local link recovery. Four consecutive simulated loss/recovery cycles passed through the framed API1 panel and scheduler; its race-detector run and host-process smoke test also passed. ARM64 and ARMv7 ELF binaries were built with Go 1.26.12. ARMv7 physical device test, long-term reliability and uninterrupted account access remain unverified. No private device configuration or service logs are included.

## 0.2.6-beta
Tests ran offline on Linux x86-64 using Go 1.26.12 and the release's vendored dependencies. Fixtures are synthetic. New regression tests fail before the fixes and pass afterward:
1. Full eight-node pool, simulated wall clock (31s between cycles): the consistently faster standby is now selected after at least three observed wins; before the fix it was never selected in 42 cycles.
2. Real loopback TLS handshakes delayed 1.65s: both simulated service responses are accepted within the same two-second deadline. In the baseline the TLS-only 1.5s limit rejected them.
3. When responses race with context expiry, a synthetic 35ms deadline is displayed with its elapsed duration, rather than zero.

Whole suite: 42 top-level tests passed in the default configuration, plus the opt-in eight-slot memory test run separately (43 of 43 total). The API1/watchdog regression simulates four Wi-Fi loss/recovery cycles. A separate process-level API1 smoke uses temporary local storage and an inactive fictional route. Targeted race checks and go vet passed. No account keys, personal profiles or real subscription data were used. Cross-compiling for ARM64 / ARMv7 is not on-device qualification; physical Wi-Fi/provider outages, prolonged use and voice response latency still require separate testing.


### Limited physical ARM64 check (2026-12-31)

Initial 0.2.6-beta candidate installed on a Station Lite 2 with YaJarvis: active gRPC route passed the stock service checks (Gemini 670 ms, YouTube 298 ms). Automatic mode enabled; 21 stored nodes, two individual approvals. An internal reserve probe recorded Gemini 1132 ms and YouTube timeout after 2001 ms. This was not a forced failover experiment. Actual provider outages, physical Wi-Fi loss/recovery, prolonged stress, power-cycle recovery and ARMv7 hardware validation remain unverified for this release.

Final release packaging changes the manifest display name to YaJarvis Xray VPN and revises documentation only. Both ARM binaries are byte-for-byte identical to the initial 0.2.6-beta candidate. No runtime logic, internal ID, API, data, permissions or trust rules changed.
