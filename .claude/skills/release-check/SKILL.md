---
name: release-check
description: Proves which commit is live for this app. Use after a deploy, or when someone asks what is running. Read-only.
allowed-tools: Bash(curl:*) Bash(git rev-parse:*) Bash(git log:*) Read
---

# Release check

Do not deploy, roll back, restart or change config. If a change looks needed, stop and ask the owner.

## Steps

1. Get the expected SHA. Use the SHA that the owner gave. If none was given, use `git rev-parse origin/main`.
2. Get the public URL from `config/deploy.yml` (`proxy.host`). If it is not there, ask the owner.
3. Run `curl -fsS https://<host>/version.json`. Read the `sha` field.
4. Run `curl -fsS -o /dev/null -w '%{http_code}' https://<host>/up`.
5. Run `curl -fsS -o /dev/null -w '%{http_code}' https://<host>/livez`.

A release is live only when both of these are true:

- `/version.json` on the public URL returns the expected SHA.
- `/up` returns 200.

## Report

Report in three parts.

1. Config: what the repo says. The expected SHA, the host, the Kamal service name.
2. Observed: what you saw now. The SHA from `/version.json`, the status codes from `/up` and `/livez`, and the UTC time of each check.
3. Unknown: what you could not check. For example the container state on the server, which needs SSH, which you do not have.

End with one line: `LIVE <sha>` or `NOT LIVE: <reason>`.
