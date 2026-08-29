# Security Policy

## Reporting a vulnerability

Please report security vulnerabilities privately rather than opening a public issue.

Use GitHub's [private vulnerability reporting](https://github.com/kooler/consolelogserver/security/advisories/new)
("Report a vulnerability" under the repository's **Security** tab), or email the
maintainer directly.

Please include:

- a description of the issue and its impact,
- steps to reproduce (a proof of concept if possible),
- affected version or commit.

You can expect an initial acknowledgement within a few days. Please give us a
reasonable window to release a fix before any public disclosure.

## Operational security notes

- **Never expose the Loki (`3100`) or MySQL (`3306`) ports to a public network.**
  The provided `docker-compose.yml` binds them to `127.0.0.1` only. Loki has no
  authentication — anyone who can reach it can read or write all tenants' logs.
- Only the `cls` gateway (`8088`) should be exposed, ideally behind a
  TLS-terminating reverse proxy.
- Keep `SESSION_SECRET` secret and rotate it if it may have leaked (rotation logs
  out all users).
- Rotate any API key that may have been exposed; keys are shown only once at
  creation and stored as SHA-256 hashes. The secret is 24 characters from
  `crypto/rand` over a 62-character alphabet (~143 bits), so a fast hash is
  sufficient: brute force is infeasible regardless of the hash's speed.
