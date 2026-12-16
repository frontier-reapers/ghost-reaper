# Security Policy

## Reporting a Vulnerability

Please report suspected security vulnerabilities **privately** using GitHub Security Advisories:

- **Report privately:** https://github.com/frontier-reapers/ghost-reaper/security/advisories/new

Do **not** open a public GitHub issue for security vulnerabilities, credential leaks, or local privilege/CSRF bypasses.

Please include:
- A clear description of the issue and affected component (`internal/server`, `internal/runner`, `internal/db`, `internal/collector`, or `.agents/skills`).
- Reproduction steps or a minimal proof of concept.
- Affected commit SHA or release tag.

## Supported Platforms & Versions

- **Windows (64-bit):** Primary supported and tested platform.
- **macOS & Linux / Wine:** Best-effort builds; not actively tested at runtime by the maintainers.
- **Versions:** Security fixes are applied to the latest `main` branch and published in subsequent `v*` releases.

## Security Model & Boundaries

- **Loopback-only HTTP boundary:** Ghost Reaper refuses non-loopback `--host` bindings and validates loopback `RemoteAddr`, `Host` + port, `Origin`, `Sec-Fetch-Site`, and JSON/header CSRF guards on all dashboard and API routes.
- **No external telemetry uploads:** Polling EVE Frontier via the local Ghost Protocol / ARMY OF ONE CLI only writes to your local SQLite database (`0700` directory / `0600` files on Unix).
- **Agent Runner & MCPs:** Launching an agent run invokes user-installed model CLIs and user-configured MCP servers. External model API calls, remote MCP destinations, and `skip_permissions` flags are controlled by operator configuration.
- **Ghost Protocol / ARMY OF ONE Pairing:** Pairing credentials are managed solely inside EVE Frontier's local registry and can be revoked at any time in **Settings → GHOST PROTOCOL** (or **ARMY OF ONE / External Programs**).
