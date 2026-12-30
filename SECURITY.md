# Security

Never post account credentials, full subscription URLs, VLESS links, generated proxy passwords or backup files in an issue. Report security issues using the repository's private vulnerability-reporting feature when available. Describe symptoms, version, architecture and redacted steps to reproduce.

The plugin is not an anonymity guarantee, device sandbox, firewall or system VPN. The local SOCKS5 listener binds only loopback and requires a generated password; the stock VPN determines which services use it. It does not silently direct connections around a failed tunnel. Native application permissions are descriptive, not an operating-system sandbox. Use the YaJarvis panel in a trusted network; HTTP does not protect import secrets against local network observation. Profiles are stored locally with mode 0600, not encrypted. Never distribute data/profile.json, data/pool.json, data/device-identity.json or backups containing secrets. Use only your own or provider-authorized ordinary VLESS configurations. Do not report app-restricted subscriptions by supplying their secret URLs.

No automatic plugin update mechanism or telemetry is bundled; configured subscriptions refresh periodically. Before updating, verify release SHA256SUMS, retain a private backup, and check free disk/RAM; see README for rollback.
