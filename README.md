# htfi

The command line for [HTFI Cloud](https://cloud.htfibuilds.com): free subdomains and static hosting.

```
htfi deploy dist --site my-site --prod
```

## Install

Linux and macOS:

```
curl -fsSL https://cloud.htfibuilds.com/install.sh | sh
```

It puts one file, `htfi`, in `~/.local/bin`. Set `HTFI_INSTALL_DIR` to use another folder.

Windows: download `htfi_windows_amd64.zip` from the [latest release](https://github.com/TobiasLogic/htfi/releases/latest), unpack it and put `htfi.exe` in a folder on your `PATH`.

With Go:

```
go install github.com/TobiasLogic/htfi/cmd/htfi@latest
```

`htfi update` installs new releases. It checks the release's signature first and refuses anything unsigned, tampered with or older than what you have. A copy installed with Go is updated with Go.

## Use

```
htfi login
htfi sites create my-site
htfi deploy dist --site my-site --prod
```

`htfi` uploads the folder your build made. It doesn't build anything itself. Only files that changed are sent, and `.env` files, `.git` and `node_modules` are never uploaded.

Without `--prod` you get a preview address and the live site stays as it is. `htfi rollback` puts an earlier deploy back.

Claim a name and point it somewhere:

```
htfi domains create yourname
htfi dns add yourname CNAME example.github.io
```

Run `htfi help` for the rest. Every command takes `--json`, and exits with a code other than 0 when it fails.

## GitHub Actions

```yaml
- run: npm ci && npm run build
- uses: TobiasLogic/htfi@v1
  with:
    token: ${{ secrets.HTFI_TOKEN }}
    dir: dist
    site: my-site
```

Pushes to the default branch go live, and pull requests get a preview address. All the inputs are in [action/README.md](action/README.md).

## API

[api/openapi.yaml](api/openapi.yaml) describes the HTTP API the command uses.

## License

MIT
