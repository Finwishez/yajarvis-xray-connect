# Xray Connect 0.1.2

## Changes
- Standalone, password-protected loopback SOCKS5 bridge using Xray-core 26.3.27; the official YaJarvis VPN still assigns services.
- VLESS TCP, gRPC, WebSocket and XHTTP, with standard TLS/REALITY; no TUN, firewall edits, direct fallback, application impersonation or HWID spoofing.
- Accepts the 3x-ui X25519MLKEM768 hint only when the upstream client fingerprint offers the hybrid group and key share. Rejects incompatible or explicitly disabled configurations.
- Persistent start/stop, local-only control, masked import, private profile file, RAM safeguards.
- Permissions: network and plugin-local storage; native executables are not sandboxed.

## Test scope
- Synthetic local tests transferred HTTP through each of the four VLESS/REALITY transports, including a Firefox gRPC configuration with explicit ML-KEM hint. A diagnostic run confirmed actual hybrid negotiation and REALITY verification on the local pair. No provider profile was used in those tests.
- Linux subprocess smoke tests covered framed API1, authentication-only loopback, process restart, profile stop/deletion, and no diagnostic leakage. The synthetic front's optional record-length cache is seeded only inside tests to avoid probing an untrusted local TLS certificate.
- Physical ARM64 YaJarvis Station Lite 2: installation, gRPC REALITY service probes for Gemini/YouTube, and native plugin disable/enable with same credential all passed. A complete software reboot of the Station also passed: the native process and saved SOCKS5 profile recovered automatically, and Gemini/YouTube probes succeeded twice. Physical power-cycle, prolonged load, and physical ARMv7 operation remain unverified. Actual performance depends on network, server, transport and hardware; no latency guarantee.
- ARM64 and ARMv7 static ELF binaries built with pinned dependencies; SHA256 verification and ZIP checks.

## Assets
Choose `jarvis-plugin-arm64.zip` for AArch64 or `jarvis-plugin-armv7.zip` for ARMv7 Linux. These are native plugins and run directly on the speaker; the official VPN remains installed. See README for setup and rollback. SHA256SUMS covers the release assets. Distribute the full `corresponding-source.tar.gz` alongside binaries to meet upstream licensing obligations. The public source archive removes a local-only private address from a negative test fixture; production sources and tested ELF binaries are unchanged.
