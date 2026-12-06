# Security Policy

## Supported versions

Security fixes target the latest `main` branch. Older commits, forks, and unofficial builds are not supported.

## Reporting a vulnerability

Do not open a public issue for a suspected vulnerability.

Use GitHub's private vulnerability reporting in the repository's **Security** tab, or contact the maintainers through a private channel listed on their GitHub profiles. Include:

- affected commit or version
- deployment mode and operating system
- reproduction steps
- impact assessment
- any suggested fix

Do not include real passwords, database DSNs, session secrets, private keys, cookies, customer data, or production logs. Replace sensitive values with placeholders. Maintainers will acknowledge reports as soon as practical, but this project does not provide a guaranteed response SLA.

## Operational security

Docker Ops Tool can control the host Docker daemon. Access to the Docker socket is effectively root-equivalent, and a compromised web session can affect every container reachable by that daemon.

- Never expose the web service directly to the public internet. Bind it to loopback, a private interface, or a VPN.
- If remote access is required, put it behind a TLS reverse proxy and add network access controls.
- Use a dedicated operating-system account with only the Docker access it needs.
- Protect `.env` with `0600` permissions. Use a strong `OPS_SESSION_SECRET` and a non-placeholder initial administrator password.
- Keep `OPS_PROJECTS_ROOTS` and `OPS_ALLOWED_HOST_PATHS` as narrow as possible.
- Treat `var/`, database backups, task logs, and audit records as sensitive. Restrict access and apply a retention policy.
- Rotate credentials immediately if a secret is exposed. Removing a secret from the latest commit does not remove it from Git history, backups, or logs.
- Review `deploy/docker-ops.service` and any reverse-proxy or Docker socket configuration before production use.

## Disclosure

Please allow time for a fix and coordinated disclosure before publishing details. Credit will be given when requested and when it is safe to do so.
