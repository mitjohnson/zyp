# zyp

zyp backs up the databases behind your containers. Add a few labels to a
container, and zyp finds it, makes a consistent dump, and hands that dump
to [restic](https://restic.net) or [rclone](https://rclone.org) for storage.
Anything that isn't in a container, such as host files or a database on
another machine, can be listed in a targets file instead.

```
discover  ->  collect  ->  back up
(docker      (pg_dump,     (restic / rclone,
 labels,      VACUUM INTO)  one or more repositories)
 files)
```

- **Labels, not lists.** Backup settings live on the container they belong
  to, so a new service is backed up as soon as it is labelled.
- **Consistent dumps.** Postgres is dumped with `pg_dump`. SQLite is copied
  with `VACUUM INTO`, so it is safe while the app is writing.
- **Cheap with restic.** Unchanged dumps keep the same mtime from run to run,
  so restic doesn't rehash or re-upload them.
- **Safe to interrupt.** A timeout or Ctrl-C stops the running tools, removes
  scratch files and exits with a meaningful code.

## Supported sources

| Kind       | How it is collected                                                                 |
| ---------- | ----------------------------------------------------------------------------------- |
| `postgres` | `pg_dump` run inside the database container, falling back to `pg_dump` on the host  |
| `sqlite`   | Read-only `VACUUM INTO` a scratch copy, read from the volume's path on the host     |
| `file`     | A file or directory, backed up in place                                             |

Containers are discovered through the Docker API. Podman works through its
Docker-compatible socket. Targets outside containers come from
[targets files](#targets-from-files).

## Install

Download an archive for your platform from
[Releases](https://github.com/mitjohnson/zyp/releases), and check it against
`checksums.txt`:

```sh
tar -xzf zyp_*_linux_amd64.tar.gz
sudo install zyp /usr/local/bin/
zyp --version
```

Or build from source (Go 1.26+):

```sh
git clone https://github.com/mitjohnson/zyp && cd zyp
go build -o zyp ./cmd/zyp
```

zyp runs these tools, which must be on your `$PATH`:

- `restic` (0.17 or later) and/or `rclone`, for the engines you use
- `pg_dump`, only if you want the host-side fallback for Postgres

## Quick start

1. Copy [`zyp.example.yaml`](zyp.example.yaml) to `zyp.yaml` and set up a
   repository. It holds secrets, so `chmod 600 zyp.yaml`.
2. If you use restic, create the repository first:
   `restic -r <remote> init`.
3. Label your containers (see below).
4. Check what zyp sees, without dumping or uploading anything:

   ```sh
   zyp discover
   ```

5. Run a backup:

   ```sh
   zyp backup
   ```

## Labelling containers

```yaml
# compose.yaml
services:
  db:
    image: postgres:18
    environment:
      POSTGRES_USER: app
      POSTGRES_PASSWORD: secret
      POSTGRES_DB: app
    labels:
      zyp.enable: "true"
      zyp.kind: postgres
      zyp.name: app-db
      zyp.pg-uri: postgres://app:secret@localhost:5432/app

  app:
    image: example/app
    volumes:
      - app-data:/data
    labels:
      zyp.enable: "true"
      zyp.kind: sqlite
      zyp.file-path: /data/app.db
      zyp.repository: offsite
      zyp.compress: "true"

volumes:
  app-data:
```

| Label                 | Applies to | Description                                                                                    |
| --------------------- | ---------- | ---------------------------------------------------------------------------------------------- |
| `zyp.enable`          | all        | Required. `true` to back up this container; `false` to skip it.                                |
| `zyp.kind`            | all        | Required. `postgres`, `sqlite` or `file`.                                                      |
| `zyp.name`            | all        | Name used for the dump. Defaults to the container name. Letters, digits, `.`, `_`, `-`.        |
| `zyp.repository`      | all        | Which repository to send it to. Defaults to `defaultRepository`.                               |
| `zyp.compress`        | all        | `true` to gzip the dump before upload. rclone only; restic already compresses.                 |
| `zyp.pg-uri`          | postgres   | Required. Connection URI, including the database name.                                         |
| `zyp.pg-restrict-key` | postgres   | Fixed key for `pg_dump --restrict-key` (alphanumeric), so unchanged databases dedupe in restic. |
| `zyp.pg-container`    | postgres   | Run `pg_dump` in this container instead of the labelled one. See [Shared database containers](#shared-database-containers). |
| `zyp.file-path`       | sqlite, file | Required. Path to the database file, or for `file` the file or directory, **inside the container**. It must be on a mounted volume. |

zyp is strict about labels, so a typo doesn't silently stop a backup. A
container with any `zyp.*` label must set `zyp.enable`, and a container with
an unknown label, or a label that doesn't apply to its kind, is reported as
an error.

Target names must be unique among containers, because a target's name picks
where its dumps go (see [Engines](#engines)). If two targets end up with the
same name (through `zyp.name`, or a `zyp.name` that matches another
container's name), both are reported as errors and neither is backed up.

Only running containers are discovered.

### Several targets per container

To back up more than one thing from a container, put each in a group:
`zyp.<group>.<label>` takes any label from the table above except
`zyp.enable`, which always covers the whole container.

```yaml
labels:
  zyp.enable: "true"
  zyp.repository: offsite            # default for every group
  zyp.db.kind: sqlite
  zyp.db.file-path: /data/app.db
  zyp.media.kind: file
  zyp.media.file-path: /data/uploads
  zyp.media.repository: local        # this group's own setting
```

### How Postgres is dumped

zyp first runs `pg_dump` inside the database container with `docker exec`.
Only the user, password and database name are taken from `zyp.pg-uri`, so
`localhost` is fine there, and the dump always matches the server's version.

If that fails, zyp runs `pg_dump` on the host with the full URI instead. In
that case the host and port must be reachable from where zyp runs, and the
host's `pg_dump` must be at least as new as the server.

### Shared database containers

When several apps share one Postgres container, label each app with its own
database and point `zyp.pg-container` at the database container. zyp runs
`pg_dump` in that container, and each dump is named after the app:

```yaml
services:
  postgres:
    image: postgres:18
    container_name: postgres

  paperless:
    image: ghcr.io/paperless-ngx/paperless-ngx
    labels:
      zyp.enable: "true"
      zyp.kind: postgres
      zyp.pg-uri: postgres://paperless:secret@postgres:5432/paperless
      zyp.pg-container: postgres
```

The database container must be running, or the target is reported as an
error. `zyp.pg-uri` is still required: zyp takes the user, password and
database from it, and uses the full URI for the host-side fallback.

### How SQLite is read

zyp converts `zyp.file-path` into the volume's path on the host and opens
the database read-only from there. zyp therefore needs read access to Docker's
volume storage (for example `/var/lib/docker/volumes`), which usually means
running it as root.

## Targets from files

For anything not in a container, such as host files, a Postgres or SQLite on
the host, or a database on another machine, list targets in a YAML file and
turn on the file provider in `zyp.yaml`:

```yaml
providers:
  file:
    enabled: true
    filename: /etc/zyp/targets.yaml
    # or, to read every *.yaml and *.yml file in a directory:
    # directory: /etc/zyp/targets.d
```

```yaml
# /etc/zyp/targets.yaml
targets:
  photos:
    kind: file
    file-path: /srv/photos
    repository: offsite
    compress: true

  billing-db:
    kind: postgres
    pg-uri: postgres://backup:secret@db.internal:5432/billing
```

Each key under `targets` is the target's name. A target takes the same keys
as the labels, without the `zyp.` prefix, except `name` (the key is the name)
and `pg-container` (Docker only). See
[`targets.example.yaml`](targets.example.yaml).

- `file-path` is a path on the host, and must be absolute. Unlike a label's
  path, it may lead through symlinks anywhere on the host: the targets file is
  yours, so zyp trusts it.
- Postgres is always dumped with `pg_dump` on the host, so the host and port
  in `pg-uri` must be reachable from where zyp runs.
- Relative `filename` and `directory` paths are relative to the directory zyp
  runs in.
- A targets file usually holds database passwords: `chmod 600` it, like
  `zyp.yaml`.

zyp is strict about targets files too. An unknown key, or one that doesn't
apply to the target's kind, is an error for that target. A file that isn't
valid YAML is an error for the whole file. With `directory`, a name used in
two files is an error, and neither target is backed up.

## Configuration

zyp reads `zyp.yaml` from the current directory, or the path given with
`--config`. See [`zyp.example.yaml`](zyp.example.yaml) for a full example.

```yaml
# Repository for targets without a zyp.repository label.
defaultRepository: local

# Limit for a whole run (discover, collect and back up). Defaults to 6h.
timeout: 6h

repositories:
  local:
    engine: restic
    remote: /srv/backups/restic
    env:
      RESTIC_PASSWORD: <password>

  offsite:
    engine: rclone
    remote: 'crypt:'
    env:
      RCLONE_CONFIG_CRYPT_TYPE: crypt
      # ...

providers:
  docker:
    enabled: true
    # Optional. Defaults to DOCKER_HOST, then the standard socket.
    # socket: unix:///run/user/1000/podman/podman.sock
  file:
    enabled: true
    filename: /etc/zyp/targets.yaml
```

| Key                 | Description                                                                         |
| ------------------- | ----------------------------------------------------------------------------------- |
| `defaultRepository` | Repository for targets that don't name one. Must be defined in `repositories`.     |
| `timeout`           | Go duration (`90m`, `6h`) for the whole run. Defaults to `6h`.                      |
| `repositories.<n>`  | `engine` (`restic` or `rclone`), `remote`, and `env` passed to that engine.        |
| `providers.docker`  | `enabled`, and an optional `socket`.                                                |
| `providers.file`    | `enabled`, and one of `filename` or `directory`.                                    |

Each repository's `env` is set only for that repository's restic or rclone
process, so credentials for one remote are never visible to another. Use it
for anything the engine reads from the environment, such as
`RESTIC_PASSWORD`, `AWS_ACCESS_KEY_ID` or `RCLONE_CONFIG_*`.

### Engines

Dumps are stored under `<name>@<provider>`, such as `app-db@docker` or
`photos@file`, so targets from different providers never overwrite each
other.

**restic** runs one `restic backup` per target, tagged `zyp` and
`<name>@<provider>`, so each target gets its own snapshots with full history.
A target's path stays the same from run to run, so restic only reads what
changed. To list one target's snapshots:
`restic -r <remote> snapshots --tag app-db@docker`.

**rclone** copies each dump to `<remote>/<name>@<provider>/`. It keeps **only
the latest copy**: each run overwrites the last one. Use restic, or versioning
on the storage side (such as B2 lifecycle rules), if you need history.

## Commands

```
zyp backup     Discover, collect, and back up everything configured
zyp discover   Show what would be backed up, as JSON
zyp --version
```

Global flag: `--config <path>` (default `zyp.yaml`).

A failure in one target doesn't stop the others: zyp logs it, carries on, and
exits non-zero at the end.

| Exit code | Meaning                                                    |
| --------- | ---------------------------------------------------------- |
| `0`       | Everything succeeded                                       |
| `1`       | At least one error, a bad config, or the run timed out     |
| `130`     | Interrupted by SIGINT (Ctrl-C)                             |
| `143`     | Stopped by SIGTERM                                         |

On SIGINT or SIGTERM, zyp stops the running tools and removes its scratch
files. Send the signal a second time to force quit.

## Scheduling

zyp runs once and exits, so schedule it with cron or a systemd timer:

```ini
# /etc/systemd/system/zyp.service
[Unit]
Description=zyp backup
Wants=network-online.target docker.service
After=network-online.target docker.service

[Service]
Type=oneshot
WorkingDirectory=/etc/zyp
ExecStart=/usr/local/bin/zyp backup
```

```ini
# /etc/systemd/system/zyp.timer
[Unit]
Description=Run zyp nightly

[Timer]
OnCalendar=*-*-* 03:00:00
RandomizedDelaySec=15m
Persistent=true

[Install]
WantedBy=timers.target
```

```sh
sudo systemctl enable --now zyp.timer
```

Only one run can happen at a time: zyp takes a lock on its scratch directory,
`~/.cache/zyp`, and a second run exits with an error while the first is
going. Make sure that directory has room for your largest dumps.

## Development

```sh
go build ./...
go vet ./...
go test -race ./...
```

Feature branches are squash-merged into `main` with
[conventional commit](https://www.conventionalcommits.org) PR titles.
[release-please](https://github.com/googleapis/release-please) keeps a
release PR open that collects them: it bumps the version and updates
`CHANGELOG.md`. Merging the release PR tags the version and creates the
GitHub release, and [GoReleaser](https://goreleaser.com) builds the archives
and attaches them to it.

To try a release build locally without publishing:
`goreleaser release --snapshot --clean`.

## License

[BSD 3-Clause](LICENSE)

