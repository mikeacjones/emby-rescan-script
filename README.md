# Emby rescan hook for Radarr and Sonarr

`emby-rescan` is a small Go program that asks Emby to scan its library after
Radarr or Sonarr imports media. It uses Emby's documented `POST
/Library/Refresh` API by default. Optional library item IDs can limit the scan
to one or more Emby libraries.

The program deliberately ignores non-import events. When Radarr or Sonarr uses
its **Test** button, the program checks `GET /System/Info` without starting a
library scan.

## Before using the hook

The built-in Emby/Jellyfin connection normally handles this. In both Radarr and
Sonarr, open **Settings > Connect**, edit the existing connection, and verify
that **Update Library** and the import/upgrade triggers are enabled. Also check
that its Test action succeeds and that Emby's real-time monitoring is enabled
for each library.

If the built-in update still does not work, this hook forces a normal Emby
library scan and does not depend on Radarr, Sonarr, and Emby representing the
media file with the same filesystem path. Disable **Update Library** on the
built-in connection when enabling this hook so each import does not request two
scans. You can keep any notification options enabled.

## Build

Build for the machine or container that runs Radarr/Sonarr:

```sh
go build -trimpath -o emby-rescan .
```

For a typical 64-bit Linux container, cross-compile a static binary:

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o emby-rescan .
```

Use `GOARCH=arm64` instead if the server is 64-bit ARM. A binary built on macOS
will not run inside a Linux container unless it is cross-compiled as above.

## Configure

1. In Emby, open **Server Dashboard > Advanced > API Keys**, create a key named
   `Radarr Sonarr Rescan`, and copy it.
2. Copy `emby-rescan.example.json` to `emby-rescan.json`.
3. Replace the placeholder API key. The example already uses this server's
   address, `http://192.168.101.240:8096/emby`.
4. Restrict and test the configuration:

```sh
chmod 600 emby-rescan.json
chmod 755 emby-rescan
./emby-rescan --config ./emby-rescan.json --check
```

`--check` verifies the URL and API key without starting a scan. Omit it to test
an actual scan request:

```sh
./emby-rescan --config ./emby-rescan.json
```

An empty `library_ids` array scans all Emby libraries. This is the simplest and
most reliable setup. To narrow the work, put the Emby library item ID in the
array. Use a separate config for Radarr and Sonarr if each should scan only its
own library:

```json
{
  "url": "http://192.168.101.240:8096/emby",
  "api_key": "YOUR_API_KEY",
  "library_ids": ["MOVIE_LIBRARY_ITEM_ID"],
  "timeout": "15s"
}
```

The server URL may include a reverse-proxy base path, such as
`https://media.example.test/emby`. The API key is sent in the `X-Emby-Token`
header rather than in the URL.

Configuration can alternatively come from command-line flags or environment
variables. Precedence is flags, environment, then the JSON file:

| JSON | Environment | Flag |
| --- | --- | --- |
| `url` | `EMBY_URL` | `--url` |
| `api_key` | `EMBY_API_KEY` | `--api-key` |
| `library_ids` | `EMBY_LIBRARY_IDS` | `--library-ids` |
| `timeout` | `EMBY_TIMEOUT` | `--timeout` |

`EMBY_RESCAN_CONFIG` can provide the config-file path. Avoid putting the API key
in the command-line arguments because process listings and application logs can
expose arguments.

## Add it to Radarr and Sonarr

The executable and config file must be visible inside the Radarr/Sonarr process
or container and readable by its service user. For Docker, mount both files into
each container, for example under `/config/scripts`.

In **Settings > Connect > + > Custom Script**, use:

```text
Path:      /config/scripts/emby-rescan
Arguments: --config /config/scripts/emby-rescan.json
```

Choose these triggers:

- Radarr: **On File Import** and **On File Upgrade**.
- Sonarr: preferably **On Import Complete** by itself, if that trigger is
  available. It avoids one full scan per episode in a season pack. On versions
  without it, use **On Import** and **On Upgrade**.

Do not enable both Sonarr's **On Import Complete** and its per-file import
triggers on the same hook, or a download will request duplicate scans.

Click **Test**. A successful test prints `Emby API connection successful` but
does not start a scan. After the next import, Radarr/Sonarr's event log should
show a zero exit code and Emby's dashboard should show a library scan.

## Language and runtime notes

Radarr and Sonarr can invoke any language or program that the operating system
can execute. An interpreted script needs its interpreter installed and usually
a valid shebang. This Go version compiles to a native executable, so the target
does not need Go installed; the binary only needs to match the target operating
system and CPU architecture.
