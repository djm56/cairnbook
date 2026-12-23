# Install a server

_Status as of 2026-11-06: M5 (Plugin) is current. M2's live run (#19) passed on 2026-11-02 on Ubuntu 24.04 with the systemd unit. M4's exit check passed by operator ruling; sections 4 and 5 of the [hand-check guide](https://github.com/djm56/cairnbook/blob/main/docs/M4-HAND-CHECK.md) are not run. Checked against the code at 8b651da._

This page sets up `cairnbook serve` on a Linux server that other machines reach, as a systemd service. It is followable from top to bottom. Where a file's full text is long, such as the systemd unit or a proxy configuration, the page links to its section in [DEPLOY.md](https://github.com/djm56/cairnbook/blob/main/docs/DEPLOY.md) and says what to do with it. The commands on this page are the ones DEPLOY.md gives, in the same order.

If you only want Cairnbook on one developer machine, read [Install-Local](Install-Local) instead.

## Quick checklist

- [ ] A Linux server with systemd, root or sudo access, and SSH to it. The live run used Ubuntu 24.04. Other distributions are not tested.
- [ ] A `cairnbook` binary for the server's CPU: `amd64` by default, or `arm64`, downloaded from a release or built (Part 1).
- [ ] The binary at `/usr/local/bin/cairnbook`.
- [ ] A service user `cairnbook`, a state directory `/var/lib/cairnbook` and a backup folder `/var/backups/cairnbook`, both mode 0700 and owned by `cairnbook`.
- [ ] A first operator key, made as the `cairnbook` user.
- [ ] Setup (a), TLS by certificate files, or setup (b), behind a reverse proxy. Pick one. Setup (b) also needs a DNS name pointing at the server, and ports 80 and 443 open.
- [ ] The systemd unit installed, with the override for your setup, and the service running.
- [ ] A firewall rule that lets clients reach the port, and nothing else. The docs do not name a firewall tool.
- [ ] `curl` to `/healthz` answers `{"status":"ok"}` from another machine.
- [ ] A backup scheduled, and one restore tried on a scratch path.

## Before you start

**The binary.** Download it from a release, build it on the server, or build it on another machine and copy it. Part 1 covers all three. In each case the server ends up with one file at `/usr/local/bin/cairnbook`.

**The two setups.** Choose one before you start. It decides how the server listens.

- **Setup (a): TLS by files.** `cairnbook serve` listens on a non-loopback address, and reads a certificate and a private key. Use it when nothing sits in front of the server.
- **Setup (b): behind a proxy.** `cairnbook serve` stays on `127.0.0.1:8788`, and a proxy such as Apache, Caddy or nginx terminates TLS and forwards to it. Use it for a server on the internet with a DNS name: the proxy gets a free certificate from Let's Encrypt. Part 3b walks through it with Apache.

Each setup has its own order of steps, because the server refuses to start in some states. [DEPLOY.md, Why the order matters](https://github.com/djm56/cairnbook/blob/main/docs/DEPLOY.md#why-the-order-matters) lists those refusals.

**Ports.** The server listens on `127.0.0.1:8788` unless `--addr` says otherwise. Port 8788 is the default, not a requirement. Any port above 1023 works, because the unit cannot bind a port below 1024.

## Part 1: The binary

Both setups need the binary at `/usr/local/bin/cairnbook` before anything else, because the key and the unit both run it.

### Option A: download a release

Use this when the [Releases page](https://github.com/djm56/cairnbook/releases) lists a release. It needs no Go and no checkout. On the server, set `V` to the release's tag, and `A` to `arm64` if `uname -m` prints `aarch64`:

```bash
V=v0.5.0-rc.1
A=amd64
mkdir -p ~/cairnbook-$V && cd ~/cairnbook-$V
curl -fLO https://github.com/djm56/cairnbook/releases/download/$V/cairnbook-$V-linux-$A.tar.gz
curl -fLO https://github.com/djm56/cairnbook/releases/download/$V/cairnbook-$V-SHA256SUMS
sha256sum -c --ignore-missing cairnbook-$V-SHA256SUMS
tar -xzf cairnbook-$V-linux-$A.tar.gz
sudo install -m 0755 cairnbook-$V-linux-$A/cairnbook /usr/local/bin/cairnbook
```

The `sha256sum` line prints `OK` beside the archive. Stop if it prints anything else, and install nothing. Keep the folder `~/cairnbook-$V`: Part 3 downloads the unit files into it.

### Option B: build on the server

On a checkout of the repository on the server, with Go 1.26 or later:

```bash
cd cairnbook
make build
sudo install -m 0755 bin/cairnbook /usr/local/bin/cairnbook
```

`make build` writes `bin/cairnbook` in the checkout.

### Option C: build on another machine and copy it

On your machine, from the checkout:

```bash
make push SERVER=<user>@<host>
```

Add `SSH_PORT=<port>` when SSH is not on port 22. `make push` does three things, in this order:

1. Builds `bin/cairnbook-linux` for Linux on `amd64`. On a server whose `uname -m` prints `aarch64`, add `LINUX_ARCH=arm64`.
2. Copies it with `scp` to `cairnbook-linux` in the **home directory of the SSH user**: `/home/you/cairnbook-linux` for the user `you`. When you connect as root, the file is in root's home directory, which a root shell reaches as `~`.
3. Runs `./cairnbook-linux version` on the server, from that home directory.

It installs nothing. On the server, install the file, using its full path:

```bash
sudo install -m 0755 /home/you/cairnbook-linux /usr/local/bin/cairnbook
```

Use the full path, not `~/cairnbook-linux`. In a root shell, such as one from `sudo -s`, `~` is `/root`, and the file is not there. `make push` copies over the old `~/cairnbook-linux` each time, so keep the previous binary under `/usr/local/bin`, as [Upgrade](Upgrade) does.

**You should see** on the server:

```bash
/usr/local/bin/cairnbook version
```

which prints `cairnbook <version>` for a release (option A), such as `cairnbook v0.5.0-rc.1`, and `cairnbook <hash>` for a build (options B and C). A binary made with a plain `go build` prints `cairnbook dev`; use `make build` or `make build-linux`, which stamp the hash. [Binaries](Binaries) explains the version strings.

## Part 2: The service user, the state directory and the backup folder

Run these on the server, as root or with sudo. The `cairnbook` user owns the database and runs the service:

```bash
sudo useradd --system --no-create-home --home-dir /var/lib/cairnbook --shell /usr/sbin/nologin cairnbook
sudo install -d -m 0700 -o cairnbook -g cairnbook /var/lib/cairnbook
sudo install -d -m 0700 -o cairnbook -g cairnbook /var/backups/cairnbook
```

`useradd` also makes the group `cairnbook`. The state directory is owner-only, so no other account on the host reads the database.

`key add` creates the database **file**, not the directory, so the directory must exist first.

The backup folder is made here, on a fresh install, so the first backup and the first upgrade have somewhere to write. Its mode is 0700 and it is owned by `cairnbook`, the same as [DEPLOY.md, Backup](https://github.com/djm56/cairnbook/blob/main/docs/DEPLOY.md#backup) gives. [Upgrade](Upgrade) relies on it.

## Part 3a: Setup (a), TLS by files

Run these in this order on a fresh host. Parts 1 and 2 come first.

### Step 1: The first key

The server needs at least one active key before it starts on a non-loopback address. Make the first key as the service user. The command creates the database file, `/var/lib/cairnbook/cairnbook.db`, at mode 0600, and prints the key once:

```bash
sudo -u cairnbook /usr/local/bin/cairnbook key add --db /var/lib/cairnbook/cairnbook.db --name ops --scope operator
```

**You should see** the key on stdout, one line starting `cairnbook_`, and on stderr `cairnbook key add: the key is shown once above`. Copy it now. The key is what you use to sign in to the web UI and to make decisions. Agents get their own keys later, see [Operations](Operations).

### Step 2: The certificate and its key

Install the certificate and key where the service user can read them, and nobody else can. Use the files your certificate authority gave you. A Let's Encrypt pair is under `/etc/letsencrypt/live/<name>/`:

```bash
sudo install -d -m 0750 -o root -g cairnbook /etc/cairnbook/tls
sudo install -m 0640 -o root -g cairnbook fullchain.pem /etc/cairnbook/tls/cert.pem
sudo install -m 0640 -o root -g cairnbook privkey.pem /etc/cairnbook/tls/key.pem
```

The server reads the certificate once, at start. When a certificate renews, the server must restart before it serves the new one. [DEPLOY.md, Certificate renewal](https://github.com/djm56/cairnbook/blob/main/docs/DEPLOY.md#setup-a-tls-by-files) has a renewal hook for `certbot`.

### Step 3: The unit, with the setup (a) override

Download the unit file for your release into the folder from Part 1, with the same `V`, and install it:

```bash
V=v0.5.0-rc.1
cd ~/cairnbook-$V
curl -fLO https://raw.githubusercontent.com/djm56/cairnbook/$V/docs/deploy/cairnbook.service
sudo install -m 0644 cairnbook.service /etc/systemd/system/cairnbook.service
```

If you built the binary (options B and C), use `docs/deploy/cairnbook.service` from your checkout instead, copied to the server. [DEPLOY.md, The systemd unit](https://github.com/djm56/cairnbook/blob/main/docs/DEPLOY.md#the-systemd-unit) explains each line of it.

Then add the override. `systemctl edit` opens an editor, and reloads systemd when you save. The override replaces `ExecStart` with the address clients reach, and the certificate files:

```bash
sudo systemctl edit cairnbook
```

```ini
[Service]
ExecStart=
ExecStart=/usr/local/bin/cairnbook serve --db /var/lib/cairnbook/cairnbook.db --addr 0.0.0.0:8788 --tls-cert /etc/cairnbook/tls/cert.pem --tls-key /etc/cairnbook/tls/key.pem
```

Use a specific LAN address in place of `0.0.0.0` when the host has more than one. The empty `ExecStart=` line is needed: it clears the one from the unit.

### Step 4: Start it

```bash
sudo systemctl daemon-reload
sudo systemctl enable --now cairnbook
sudo systemctl status cairnbook
```

**You should see** `active (running)`. The log line in Part 5, step 2 should show `tls=true`.

### Step 5: The firewall

Open the port to the clients only, not to the whole internet. The docs do not name a firewall tool; use the one the host has. Remember that the server's port is the one in the `--addr` override.

## Part 3b: Setup (b), behind a reverse proxy

Run these in this order. Parts 1 and 2 come first. This part puts the proxy on the same host as the server, which is the usual case. The steps use Apache with a free certificate from Let's Encrypt; [DEPLOY.md, Setup (b)](https://github.com/djm56/cairnbook/blob/main/docs/DEPLOY.md#setup-b-behind-a-reverse-proxy) has Caddy and nginx configurations to use in step 3 instead.

### Step 1: The name and the ports

Before you start:

- **A DNS name for the server**, such as `cairnbook.example.net`, with an `A` record (and an `AAAA` record for IPv6) pointing at the server's public address. Check it from any machine with `dig +short cairnbook.example.net`; it should print the server's address. Let's Encrypt checks the name in step 4, so it must resolve first.
- **Ports 80 and 443 open** to the internet. Let's Encrypt uses port 80, and clients use 443. With `ufw`, that is `sudo ufw allow 80,443/tcp`. Do not open port 8788: the server listens only on `127.0.0.1`.

### Step 2: The unit and its proxy override

The server runs as a systemd unit, `cairnbook.service`, which listens on `127.0.0.1:8788`. A second file, a systemd drop-in, adds `--behind-proxy`. Without that flag the web UI refuses every form, sign-in included, because the proxy speaks `https` to the browser and plain `http` to the server.

Download both files for your release into the folder from Part 1. Use the same `V` as in Part 1:

```bash
V=v0.5.0-rc.1
cd ~/cairnbook-$V
curl -fLO https://raw.githubusercontent.com/djm56/cairnbook/$V/docs/deploy/cairnbook.service
curl -fLO https://raw.githubusercontent.com/djm56/cairnbook/$V/docs/deploy/cairnbook-behind-proxy.conf
```

If you built the binary (options B and C), use `docs/deploy/cairnbook.service` and `docs/deploy/cairnbook-behind-proxy.conf` from your checkout instead, copied to the server.

Install them, then start the server:

```bash
sudo install -m 0644 cairnbook.service /etc/systemd/system/cairnbook.service
sudo install -D -m 0644 cairnbook-behind-proxy.conf /etc/systemd/system/cairnbook.service.d/cairnbook-behind-proxy.conf
sudo systemctl daemon-reload
sudo systemctl enable --now cairnbook
sudo systemctl status cairnbook --no-pager
sudo journalctl -u cairnbook -n 5 --no-pager
```

**You should see** `active (running)`, and in the journal a listening line with `behind_proxy=true` and a warning that there is `no active API key`. That warning is expected: on loopback the server starts with no key, and refuses every call with 401 until step 3 makes one.

### Step 3: The first key

Make the operator key, as the service user. The command adds the key to the database the server is using, and prints it once:

```bash
sudo -u cairnbook /usr/local/bin/cairnbook key add --db /var/lib/cairnbook/cairnbook.db --name ops --scope operator
```

**You should see** the key on stdout, one line starting `cairnbook_`, and on stderr `cairnbook key add: the key is shown once above`. Copy it into your password manager now. It signs you in to the web UI. Agents get their own keys later ([Operations](Operations)). The server picks the key up at once; it needs no restart.

### Step 4: Apache and the certificate

Set `DOMAIN` to the name from step 1, then install Apache and certbot if the host does not have them (the commands are for Debian and Ubuntu), and enable the modules the site needs:

```bash
DOMAIN=cairnbook.example.net
sudo apt install apache2 certbot python3-certbot-apache
sudo a2enmod proxy proxy_http headers ssl
```

Write the site. It forwards everything to the server, keeps the `Host` header (the web UI refuses a form whose origin does not match it), caps a request at 1 MiB, and logs no `Authorization` header, which carries the key:

```bash
sudo tee /etc/apache2/sites-available/$DOMAIN.conf >/dev/null <<EOF
<VirtualHost *:80>
    ServerName $DOMAIN

    ProxyPreserveHost On
    ProxyRequests Off
    ProxyPass        / http://127.0.0.1:8788/
    ProxyPassReverse / http://127.0.0.1:8788/
    RequestHeader set X-Forwarded-Proto "https"
    LimitRequestBody 1048576

    ErrorLog  \${APACHE_LOG_DIR}/cairnbook-error.log
    CustomLog \${APACHE_LOG_DIR}/cairnbook-access.log combined
</VirtualHost>
EOF
sudo a2ensite $DOMAIN
sudo apache2ctl configtest && sudo systemctl reload apache2
```

`configtest` should print `Syntax OK`. Then get the certificate:

```bash
sudo certbot --apache -d $DOMAIN
```

The first time, certbot asks for an email address and for you to agree to Let's Encrypt's terms. It then adds an `https` site, `$DOMAIN-le-ssl.conf`, with the same lines, and a redirect from `http` to `https`. It renews the certificate by itself. The server needs no restart on renewal, because Apache holds the certificate.

### Step 5: Check it from another machine

On your own machine, not the server:

```bash
curl -sS https://cairnbook.example.net/healthz
```

**You should see** `{"status":"ok"}`. Then open `https://cairnbook.example.net/ui/` and sign in with the key from step 3. A `curl` from the server itself to its own public name can time out behind NAT; check from another machine.

### A proxy on another host

When the proxy is not on this server, the server must listen on an address the proxy reaches, with `--behind-proxy`. Such a server refuses to start with no key, so make the key first: Part 2, then step 3's `key add`, then step 2 with the drop-in changed to `--addr <address>:8788`, the LAN address the proxy reaches. Firewall port 8788 to the proxy's address only. [DEPLOY.md, Setup (b)](https://github.com/djm56/cairnbook/blob/main/docs/DEPLOY.md#setup-b-behind-a-reverse-proxy) has the override.

## Part 4: Ports, addresses and the refusals

The server checks its settings in a fixed order, and refuses to start when they are wrong. These are the refusals you are most likely to see, with the text the server prints:

| Setting | What the server refuses | The message |
|---|---|---|
| `--addr` is not loopback, and there are no TLS files and no `--behind-proxy` | Start | `the address is not loopback, so it needs TLS: give --tls-cert and --tls-key, or --behind-proxy if a proxy in front terminates TLS` |
| `--addr` is not loopback, and there is no active key | Start | `the address is not loopback, so it needs at least one active API key (DESIGN §8)` |
| `--tls-cert` without `--tls-key`, or the reverse | Start (usage error, exit 2) | `--tls-cert and --tls-key go together: give both, or neither` |
| A loopback address and no key | Starts, with a warning | `no active API key: every call will be refused with 401 until a key exists` |

The bind rules, and the reasoning, are in [DEPLOY.md, Why the order matters](https://github.com/djm56/cairnbook/blob/main/docs/DEPLOY.md#why-the-order-matters).

## Part 5: Verify

Run these after the server starts.

1. **The service is running.**

   ```bash
   sudo systemctl status cairnbook
   ```

   **You should see** `active (running)`.

2. **The log names the setup.** The listening line shows the address, `tls=`, `behind_proxy=`, `active_keys=` and `backup_dir=` (empty unless you give `--backup-dir`):

   ```bash
   sudo journalctl -u cairnbook -n 20
   ```

   Setup (a) shows `tls=true`. Setup (b) shows `behind_proxy=true`. `active_keys` counts the keys active when the server started, so it can read `0` after a key was added while it ran. `cairnbook key list` shows the keys as they are now.

3. **`/healthz` answers from another machine.** For setup (a), the server's own address and port:

   ```bash
   curl -sS https://<host>:8788/healthz
   ```

   For setup (b), the proxy's name, with no port:

   ```bash
   curl -sS https://cairnbook.example.net/healthz
   ```

   **You should see** `{"status":"ok"}`. Do not use `curl -k`. A certificate error is a fault to fix, not to skip. `/healthz` shows no version. Use `cairnbook version` on the server for that.

4. **A client reaches the server.** On a client with a key, from the project folder, run `cairnbook doctor`. Its `reach` line should read `ok`. [Checks](Checks) explains the operator check.

5. **The web UI signs in.** Open `https://<host>:8788/ui/` for setup (a), or `https://cairnbook.example.net/ui/` for setup (b), and sign in with the operator key from Part 3. A viewer key can read every page but change nothing. An agent key is refused at sign-in.

## Part 6: After the install

- **More keys.** Make one agent key per machine that runs agents, and a viewer key for anyone who only reads the web UI. Each prints once:

  ```bash
  sudo -u cairnbook /usr/local/bin/cairnbook key add --db /var/lib/cairnbook/cairnbook.db --name agent-laptop --scope agent
  sudo -u cairnbook /usr/local/bin/cairnbook key add --db /var/lib/cairnbook/cairnbook.db --name viewer --scope viewer
  ```

  The agent key goes on its machine, as [Install-Plugin](Install-Plugin), section 3, shows. [Operations](Operations) covers roles, listing and revoking.
- **Backups.** Copy this line into `/etc/cron.d/cairnbook-backup`, to back up every night at 02:30 into the folder made in Part 2:

  ```cron
  30 2 * * * cairnbook /usr/local/bin/cairnbook backup --db /var/lib/cairnbook/cairnbook.db "/var/backups/cairnbook/cairnbook-$(date -u +\%Y\%m\%dT\%H\%M\%SZ).db"
  ```

  Old copies are deleted only by `cairnbook backup prune`. Read its dry run by hand first, then add its cron line, as [Operations](Operations) shows. Check once that a copy restores, on a scratch path: [DEPLOY.md, Backup](https://github.com/djm56/cairnbook/blob/main/docs/DEPLOY.md#backup) and [Restore](https://github.com/djm56/cairnbook/blob/main/docs/DEPLOY.md#restore) have the cautions.
- **Sign-in attempts (setup b).** The server throttles both sign-in forms per client address, with one throttle shared by `POST /ui/signin` and `POST /ui/signin/key`; it answers `429` before any work once its window is full. A key has 256 random bits, so guessing one is not the risk, but a flood of attempts is. A limit at the proxy or the firewall is required: it must cover both `POST /ui/signin` and `POST /ui/signin/key`, per client address. It does not replace the server's throttle; the two together cover floods, and the proxy or firewall is also where an attack from many addresses is blocked. These guides give no configuration for it.
- **Upgrades.** Read [Upgrade](Upgrade) before you replace the binary. A newer build changes the database when it starts, and the older build cannot open that database again.
- **Logs.** `journalctl -u cairnbook`. The server never logs a header, a body or a key.

If a step does not match what you see, read [Troubleshooting](Troubleshooting).
