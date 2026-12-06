# Contributing

Thanks for taking the time to improve Docker Ops Tool.

## Before opening an issue

- Search existing issues first.
- Include the affected commit or version, operating system, Go version, Docker version, and clear reproduction steps.
- Do not paste real passwords, DSNs, session secrets, cookies, private keys, customer data, or production logs.
- Report security issues privately as described in [SECURITY.md](SECURITY.md).

## Development requirements

- Go 1.26.11 or newer
- Node.js 20 or newer for the JavaScript syntax check
- MySQL 8.0+ for a real local run
- Docker CLI and a reachable Docker daemon for real deployment testing

The unit tests use fake Docker and Git commands where possible, so they do not require a production Docker daemon or a populated database.

## Local checks

Run these commands before opening a pull request:

```bash
gofmt -w $(find . -name '*.go' -not -path './vendor/*')
node --check web/static/app.js
go vet ./...
go test -race -count=1 ./...
make build
```

For a browser-level check, create a local `.env` from `.env.example`, run migrations, start the service, and verify the changed flow in the UI.

## Pull requests

- Keep changes focused and explain the user-visible behavior.
- Add or update tests for behavior changes.
- Update `README.md`, `docs/design.md`, or `.env.example` when setup or behavior changes.
- Do not commit `.env`, `.env.local`, `var/`, `build/`, logs, database backups, credentials, or generated test artifacts.
- Do not use `git add -f` to bypass `.gitignore`.
- Mention any security impact and how it was tested.

By contributing, you agree that your contribution is licensed under the repository's [MIT License](LICENSE).
