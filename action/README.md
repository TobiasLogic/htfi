# HTFI Cloud deploy

Uploads the folder your build produces to an HTFI Cloud static site. It doesn't build anything, so run your own build step first.

```yaml
name: Deploy
on:
  push:
    branches: [main]
  pull_request:

jobs:
  deploy:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v7
      - run: npm ci && npm run build
      - uses: TobiasLogic/htfi@v1
        id: htfi
        with:
          token: ${{ secrets.HTFI_TOKEN }}
          dir: dist
          site: my-site
      - run: echo "Deployed to ${{ steps.htfi.outputs.url }}"
```

Pushes to the default branch go live. Pull requests get a preview address and leave the live site alone. Set `production` to `true` or `false` to choose yourself.

## The token

In the dashboard, open Account, then API tokens, and create one with Reach set to the one site this repository deploys. That token can read and deploy that site and nothing else. Save it as a repository secret named `HTFI_TOKEN`.

GitHub doesn't give secrets to pull requests from forks, so those runs stop with "The token input is empty". That's expected.

## Inputs

| Input | Default | |
|---|---|---|
| `token` | required | API token with the sites scope |
| `dir` | from `htfi.json` | Build output folder |
| `site` | from `htfi.json` | Site name |
| `production` | `auto` | `auto`, `true` or `false` |
| `spa` | `false` | Send unknown paths to `index.html` |
| `version` | `latest` | CLI release to use, like `v0.3.1` |
| `api` | `https://cloud.htfibuilds.com` | API address |

## Outputs

| Output | |
|---|---|
| `url` | The site's address when the deploy went live, otherwise the preview address |
| `preview-url` | This deploy's own address |
| `deploy-id` | For `htfi rollback` |
| `status` | `ready`, or `held` while a new account's login page waits for review |
| `live` | `true` when this deploy is now live |

The action downloads the `htfi` CLI from this repository's releases and checks it against the release's `checksums.txt` before running it. `.env` files, `.git` and `node_modules` folders, and OS junk files are never uploaded.
