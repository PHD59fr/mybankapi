# 🏦 mybankapi

> **Your bank accounts as a JSON API: self-hosted, read-only, script-friendly.**

mybankapi is a small Go service that fetches your balances and transactions through [Enable Banking](https://enablebanking.com/) (PSD2), stores them in SQLite, and serves them as a **JSON API**, a **web UI** and a **terminal view**.

No scraping, no cookies, and your bank password never goes through this program.

```mermaid
flowchart LR
    A[Your bank] -->|PSD2| B[Enable Banking]
    B --> C[mybankapi sync]
    C --> D[(banque.db)]
    D --> E[JSON API]
    D --> F[Web UI]
    D --> G[Terminal view]
```

You authorize each bank once, on its own pages. mybankapi then keeps a local history that you can query at will, without calling the bank on every request.

**Contents:** [Features](#-features) · [Quick start](#-quick-start) · [Web UI](#%EF%B8%8F-web-ui) · [Commands](#-commands) · [Configuration](#%EF%B8%8F-configuration) · [API](#-api) · [Security](#-security-and-data) · [Development](#-development)

---

## ✨ Features

| Feature       | Description                                             |
| ------------- | ------------------------------------------------------- |
| JSON API      | Accounts, transactions, monthly totals, on-demand sync  |
| Web UI        | Dashboard with charts, account management, mobile  |
| Terminal view | The same data, over SSH or in your shell                |
| History       | Accumulates in SQLite, with an ID per transaction       |
| CSV export    | One file with every transaction                         |
| API key       | Failed attempts are rate limited                        |
| Tiny image    | Static binary on `scratch`, about 5 MB, amd64 and arm64 |

---

## 🚀 Quick start

### 1. Set up Enable Banking

1. Sign in on [enablebanking.com](https://enablebanking.com/sign-in/).
2. Add an application in the **production** environment, with a redirect URL such as `https://localhost/callback`.
3. Keep the downloaded `<app-id>.pem` private key, without renaming it.
4. Use **Activate by linking accounts** for each of your banks.

This _restricted mode_ only gives access to the accounts you linked yourself.

### 2. Prepare a folder

Start in an empty folder, or in a clone of this repository:

```bash
mkdir -p data config
cp /path/to/<app-id>.pem config/
chmod 700 data config && chmod 600 config/*.pem
echo "API_KEY=$(openssl rand -hex 32)" > .env
```

In a clone, you can instead `cp .env.example .env` and fill in `API_KEY`.

### 3. Run it

<details open>
<summary><b>With Docker</b></summary>

```bash
docker pull phd59fr/mybankapi:latest

mb() { docker run --rm -it --user "$(id -u):$(id -g)" -e TERM \
  -v "$PWD/data:/data" -v "$PWD/config:/config" phd59fr/mybankapi "$@"; }

mb link N26   # your bank, as listed by: mb banks
mb sync

docker run -d --name mybankapi --restart unless-stopped \
  --user "$(id -u):$(id -g)" --env-file .env -p 127.0.0.1:8080:8080 \
  -v "$PWD/data:/data" -v "$PWD/config:/config" phd59fr/mybankapi
```

To update:

```bash
docker pull phd59fr/mybankapi:latest
docker rm -f mybankapi   # then run the "docker run -d" command again
```

</details>

<details>
<summary><b>With Docker Compose</b></summary>

With the `compose.yaml` of this repository:

```bash
export PUID=$(id -u) PGID=$(id -g)

docker compose run --rm mybankapi link N26
docker compose run --rm mybankapi sync
docker compose up -d
```

To update: `docker compose pull && docker compose up -d`.

</details>

Then open <http://127.0.0.1:8080>: any user name, and `API_KEY` as password.

### Linking a bank

`link` prints a URL. Open it, approve the access with your bank, then paste back the address of the page you land on. That page may fail to load, which is expected.

Run `sync` **right after** `link`: many banks only give the full history for a short time after the authorization, and often 90 days afterwards.

An authorization lasts 180 days at most, depending on the bank. Run `link` again when it expires.

---

## 🖥️ Web UI

A responsive dashboard, usable on a phone:

- **Dashboard**: total balance, latest transactions, bank authorization expiry, and charts of the net result, money in and out, and spending by label.
- **Transactions** and **Monthly**: search, date filters and totals by month.
- **Accounts**: connect or renew a bank, rename an account, or remove it. Its history is only deleted if you ask for it.
- **Settings**: automatic sync, API keys (create, regenerate or delete) and turning the web UI off.
- **Automatic sync**: chosen on the **Settings** page, from every minute to every 24 hours. An open page reloads its data every minute. Banks often limit background access to 4 times a day, so intervals under 6 hours may get syncs refused. The **Sync** button tells the bank that you are present (your IP address and browser headers are sent to Enable Banking), so this limit should not apply to it; automatic and command-line syncs stay background accesses.

The web UI can be turned off from the **Settings** page, or with `web off`. The data API keeps working, while the page and the `/api/settings/` routes answer `404`. Only a command turns it on again, without a restart:

```bash
docker exec mybankapi /mybankapi web on                  # Docker
docker compose exec mybankapi /mybankapi web on          # Docker Compose
./mybankapi web on                                       # from source
```

Connecting a bank from the web UI follows the same steps as `link`. A new name is shown in the web UI and in the `account` field of `/showbanks`. The `/api/` account keys, the CSV export and the terminal view keep the original one.

The charts use [Highcharts](https://www.highcharts.com/), which your browser downloads from jsDelivr. The version is pinned and its hash checked. Highcharts is **not** covered by the MIT license of this project: commercial use needs a license from Highsoft.

---

## 🧰 Commands

| Command                  | Purpose                                          |
| ------------------------ | ------------------------------------------------ |
| `banks [NAME] [COUNTRY]` | List supported banks (`FR` by default)           |
| `link NAME [COUNTRY]`    | Authorize a bank                                 |
| `sync`                   | Fetch balances and recent transactions (30 days) |
| `sync full`              | Read again all the history the bank gives        |
| `export`                 | Write `operations.csv` in the data folder        |
| `tui`                    | Terminal view                                    |
| `serve`                  | Web UI and API (default in the image)            |
| `key NAME`               | Create an API key and print it                   |
| `web on\|off`            | Turn the web UI on or off                        |

The first sync of an account always reads all the available history.

### Terminal view keys

| Key           | Action           |
| ------------- | ---------------- |
| `↑` `↓`       | Scroll           |
| `←` `→` `Tab` | Switch account   |
| `/`           | Search           |
| `m`           | Monthly totals   |
| `Esc`         | Clear the search |
| `q`           | Quit             |

---

## ⚙️ Configuration

| Variable                  | In the image   | Description                                      |
| ------------------------- | -------------- | ------------------------------------------------ |
| `API_KEY`                 | first start    | First key of the API and the web UI              |
| `MYBANKAPI_DATA`          | `/data`        | Folder of `banque.db`                            |
| `MYBANKAPI_CONFIG`        | `/config`      | Private key and bank sessions                    |
| `MYBANKAPI_ADDR`          | `0.0.0.0:8080` | Listen address (`127.0.0.1:8080` outside Docker) |
| `MYBANKAPI_SYNC_INTERVAL` | off            | Automatic sync, such as `8h` (`1m` or more). The choice made in the web UI wins  |

`PUID` and `PGID` are only used by `compose.yaml`, to run the container as your user.

---

## 📡 API

| Route                 | Content                                                       |
| --------------------- | ------------------------------------------------------------- |
| `GET /health`         | Liveness, no key needed                                       |
| `GET /api/accounts`   | Latest balance of each account                                |
| `GET /api/operations` | Transactions: `account`, `q`, `from`, `to`, `limit`, `offset` |
| `GET /api/monthly`    | Monthly totals: `account`, `q`, `from`, `to`                  |
| `GET /api/status`     | Expiry of each bank authorization                             |
| `POST /api/sync`      | Sync now                                                      |
| `GET /showbanks`      | All transactions, as a flat list                              |

The web UI manages accounts through the `/api/settings/` routes. The API key therefore also allows linking banks, removing accounts and deleting their history.

`from` and `to` are dates such as `2026-12-01`. `limit` defaults to 100, up to 10000.

### Authentication

Every request except `/health` needs an API key.

`API_KEY` creates the first key on the first start. It is ignored afterwards: manage keys on the **Settings** page, where each script or device can have its own. Keys are stored hashed in `banque.db` and shown only once. Every key gives full access. If you lose them all, create one with `docker exec mybankapi /mybankapi key recovery`.

Send it in one of these forms:

| Method     | Example                       |
| ---------- | ----------------------------- |
| Header     | `X-Api-Key: <key>`            |
| Bearer     | `Authorization: Bearer <key>` |
| Basic auth | key as password (browsers)    |

After 10 failed attempts in a minute, a client IP gets `429` until the window ends.

### Example

```bash
curl -H "X-Api-Key: your-secret-key" \
  "http://localhost:8080/api/operations?from=2026-12-01&limit=1"
```

```json
{
  "total": 42,
  "items": [
    {
      "id": "9f2c4b1e7a0d4c6f8b3a5e1d2c7f9a04",
      "account": "N26 EUR 123456",
      "date": "2026-12-14",
      "amount": -42.5,
      "currency": "EUR",
      "label": "MONOPRIX",
      "status": "BOOK"
    }
  ]
}
```

### The `/showbanks` format

A flat list of all transactions, with amounts and dates as French-formatted text:

```json
[
  {
    "id": "9f2c4b1e7a0d4c6f8b3a5e1d2c7f9a04",
    "from": "MONOPRIX",
    "amount": "-42,50",
    "date": "14/12/2026",
    "account": "N26 EUR 123456",
    "connection": "N26"
  }
]
```

The `X-Data-Fetched-At` header gives the time of the oldest balance in the database.

### Transaction IDs

`id` comes from the account and the bank reference, so it stays the same from one sync to the next. It may change when a pending transaction is booked. Without a bank reference, it is derived from the date, amount, label and status.

---

## 🔐 Security and data

- `config/` holds your private key and bank sessions: never share it.
- `data/` holds your transactions, unencrypted: protect it and back it up.
- In this repository, git and the Docker build ignore your key, sessions and data.
- The service speaks plain HTTP. To reach it from another machine, put it behind a TLS reverse proxy, and use a long random key (`openssl rand -hex 32`).

---

## ⚠️ Limitations

- Read-only: no payments or transfers.
- Only the banks and accounts that Enable Banking provides.
- Banks limit background access, often to 4 times a day.
- Transfers between your own accounts count in both monthly income and spending.

---

## 🛠️ Development

Run from source:

```bash
go build -o mybankapi .

export MYBANKAPI_CONFIG="$PWD/config" MYBANKAPI_DATA="$PWD/data"
./mybankapi link N26
./mybankapi sync
API_KEY="your-secret-key" ./mybankapi serve
```

Test, and build the image:

```bash
go test ./...
docker build -t phd59fr/mybankapi .
```

```text
main.go            Enable Banking client, sync, storage, CLI
server.go          HTTP server, routes, authentication
showbanks.go       Flat export format of /showbanks
totals.go          Monthly totals
tui.go             Terminal view
web/index.html     Web UI, embedded in the binary
```

Bug reports, ideas and pull requests are welcome.

---

## 📄 License

[MIT](LICENSE). Highcharts, used by the web UI, has [its own license](https://www.highcharts.com/license).
