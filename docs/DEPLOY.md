# Deploying `cairnbook serve`

This is how to run `cairnbook serve` on a server that other machines reach. It covers
the two TLS setups of [DESIGN.md §5.3](DESIGN.md#53-the-server) (decision D20), the
systemd unit, keys, backup and restore, and upgrades. The wiki's
[Install-Server](https://github.com/djm56/cairnbook/wiki/Install-Server) page
walks through the same install in order, and
[Upgrade](https://github.com/djm56/cairnbook/wiki/Upgrade) gives the upgrade
steps in more detail. The client side is in the wiki's
[Install-Local](https://github.com/djm56/cairnbook/wiki/Install-Local) and
[Quick-Start](https://github.com/djm56/cairnbook/wiki/Quick-Start) pages, and in
[M2-LIVE-RUN.md](M2-LIVE-RUN.md). The wiki is canonical for the procedures.

Every command below runs on the server, as root or with `sudo`, unless it says
`sudo -u cairnbook`.

## Ports

`cairnbook serve` listens on `127.0.0.1:8788` by default. Loopback needs no TLS. Any other
address needs TLS files, or `--behind-proxy` when a proxy in front terminates TLS
(D20). A non-loopback address with neither is refused at start, and so is one with no
active API key.

## Install the binary

Both setups need `cairnbook` at `/usr/local/bin/cairnbook` before anything else, because the
key and the unit both run it.

From a release, with no Go and no checkout: download `cairnbook-<version>-linux-amd64.tar.gz`
(or `-linux-arm64` when `uname -m` prints `aarch64`) and `cairnbook-<version>-SHA256SUMS` from
the [Releases page](https://github.com/djm56/cairnbook/releases) into one folder on the server,
then:

```bash
sha256sum -c --ignore-missing cairnbook-<version>-SHA256SUMS
tar -xzf cairnbook-<version>-linux-amd64.tar.gz
install -m 0755 cairnbook-<version>-linux-amd64/cairnbook /usr/local/bin/cairnbook
```

Stop if `sha256sum` prints anything but `OK` for the archive. [Install-Server](https://github.com/djm56/cairnbook/wiki/Install-Server),
Part 1, option A, gives the download commands.

From a checkout, `make build` writes `bin/cairnbook`:

```bash
install -m 0755 bin/cairnbook /usr/local/bin/cairnbook
```

To build on another machine instead, such as a Mac, run `make build-linux` there. It
writes `bin/cairnbook-linux` for Linux on `amd64`; add `LINUX_ARCH=arm64` when the server's
`uname -m` prints `aarch64`. `make push SERVER=<user>@<server>` builds it, copies it to
`~/cairnbook-linux` on the server, and runs its `version` there; add `SSH_PORT=<port>` when
SSH is not on port 22. Then install that file in
place of `bin/cairnbook`, here and in [Upgrade](#upgrade). Name it by its full path,
`/home/you/cairnbook-linux` for the user `you`: in a root shell, such as one opened with `sudo -s`, `~` is
`/root`, and the file is not there.

## Choose a setup

- **(a) TLS by files.** `cairnbook serve` listens on a non-loopback address and reads a
  certificate and key. Use it when no proxy sits in front.
- **(b) Behind a reverse proxy.** `cairnbook serve` stays on loopback, and a proxy such as
  Caddy or nginx terminates TLS and forwards to it. Use it when a proxy is already
  there. The default unit below is set up for (b).

Each setup has its own numbered order below. Follow it from the top on a fresh host.
The order matters, because the server refuses to start in some states (see
[Why the order matters](#why-the-order-matters)):

- The server needs at least one active API key before it accepts calls (see
  [Keys](#keys)). On a **non-loopback** address it refuses to start without one.
- A key can only be made once the service user and its state directory exist, because
  `key add` creates the database file, not the directory it goes in.

### Setup (a): TLS by files

Run these in this order, on a fresh host. Each step needs the ones before it.

1. **Create the service user.** It owns the database and runs the service:

   ```bash
   useradd --system --no-create-home --home-dir /var/lib/cairnbook --shell /usr/sbin/nologin cairnbook
   ```

2. **Create the state directory**, owner-only, owned by that user:

   ```bash
   install -d -m 0700 -o cairnbook -g cairnbook /var/lib/cairnbook
   ```

3. **Make the first key**, as the service user. The server needs it to start on a
   non-loopback address. `key add` creates the database file and prints the key once;
   copy it now (see [Keys](#keys)):

   ```bash
   sudo -u cairnbook /usr/local/bin/cairnbook key add --db /var/lib/cairnbook/cairnbook.db --name ops --scope operator
   ```

4. **Install the certificate and key**, where the service user can read them and
   nobody else can. The group `cairnbook` exists after step 1. Use the files your CA gave
   you (a Let's Encrypt pair is under `/etc/letsencrypt/live/<name>/`):

   ```bash
   install -d -m 0750 -o root -g cairnbook /etc/cairnbook/tls
   install -m 0640 -o root -g cairnbook fullchain.pem /etc/cairnbook/tls/cert.pem
   install -m 0640 -o root -g cairnbook privkey.pem /etc/cairnbook/tls/key.pem
   ```

5. **Install the unit, then the setup (a) override.** The unit is in
   [The systemd unit](#the-systemd-unit). The override replaces `ExecStart` with the
   address your clients reach and the TLS files. `systemctl edit` opens an editor and
   reloads systemd when you save:

   ```bash
   install -m 0644 docs/deploy/cairnbook.service /etc/systemd/system/cairnbook.service
   systemctl edit cairnbook
   ```

   ```ini
   [Service]
   ExecStart=
   ExecStart=/usr/local/bin/cairnbook serve --db /var/lib/cairnbook/cairnbook.db --addr 0.0.0.0:8788 --tls-cert /etc/cairnbook/tls/cert.pem --tls-key /etc/cairnbook/tls/key.pem
   ```

   Use a specific LAN address in place of `0.0.0.0` if the host has more than one.

6. **Start it:**

   ```bash
   systemctl daemon-reload
   systemctl enable --now cairnbook
   systemctl status cairnbook
   ```

   The server's log says `tls=true`. Open the port in the firewall to the clients only.

**Use a high port.** The unit's `CapabilityBoundingSet=` is empty, so the service
cannot bind a port below 1024: `:443` fails with "permission denied". Port 8788, or
any port above 1023, is the supported choice. To serve on 443, use setup (b) with a
proxy.

**Certificate renewal needs a restart.** `cairnbook serve` reads the certificate and key
once, at start. A certificate renewed on disk is not served until the server restarts,
and clients then fail verification when the old one expires. With Let's Encrypt's
`certbot`, a deploy hook copies the renewed pair and restarts the service. Put it in
`/etc/letsencrypt/renewal-hooks/deploy/cairnbook.sh`, mode 0755. `certbot` runs it only
after a successful renewal, and sets `RENEWED_LINEAGE`:

```sh
#!/bin/sh
set -eu
install -m 0640 -o root -g cairnbook "$RENEWED_LINEAGE/fullchain.pem" /etc/cairnbook/tls/cert.pem
install -m 0640 -o root -g cairnbook "$RENEWED_LINEAGE/privkey.pem" /etc/cairnbook/tls/key.pem
systemctl restart cairnbook
```

The restart drops calls in flight for a moment; clients retry. With another CA, do the
same: copy the new files in, then `systemctl restart cairnbook`.

### Setup (b): behind a reverse proxy

The unit listens on `127.0.0.1:8788`, so only processes on this host reach it. The
proxy terminates TLS and forwards to that address. Run these in this order, on a
fresh host:

1. **Create the service user:**

   ```bash
   useradd --system --no-create-home --home-dir /var/lib/cairnbook --shell /usr/sbin/nologin cairnbook
   ```

2. **Create the state directory** before any `key add`, which creates the database
   file and not its directory:

   ```bash
   install -d -m 0700 -o cairnbook -g cairnbook /var/lib/cairnbook
   ```

3. **Install the unit and its proxy override, and start it.** The override,
   [deploy/cairnbook-behind-proxy.conf](deploy/cairnbook-behind-proxy.conf), adds
   `--behind-proxy` (below says why). From a checkout, the two files are in `docs/deploy/`.
   Without one, download them for the release you installed, with `V` set to its tag:
   `curl -fLO https://raw.githubusercontent.com/djm56/cairnbook/$V/docs/deploy/cairnbook.service`,
   and the same for `cairnbook-behind-proxy.conf`. On loopback the server may start with
   no key; it prints `no active API key` and refuses every call with 401 until one exists:

   ```bash
   install -m 0644 docs/deploy/cairnbook.service /etc/systemd/system/cairnbook.service
   install -D -m 0644 docs/deploy/cairnbook-behind-proxy.conf /etc/systemd/system/cairnbook.service.d/cairnbook-behind-proxy.conf
   systemctl daemon-reload
   systemctl enable --now cairnbook
   systemctl status cairnbook
   ```

   The journal's listening line should show `behind_proxy=true`.

4. **Make the first key**, as the service user (see [Keys](#keys)):

   ```bash
   sudo -u cairnbook /usr/local/bin/cairnbook key add --db /var/lib/cairnbook/cairnbook.db --name ops --scope operator
   ```

5. **Configure the proxy**, as below, and reload it.

On this path the web UI needs `--behind-proxy`, and the shipped unit does not pass it.
Without the flag the UI refuses every form, sign-in included, because its origin check
expects `http://` while the browser sends the `https://` origin. Step 3 installs the
override that adds it. Its text is below; `systemctl edit cairnbook` can add the same
lines instead of the file, followed by `systemctl daemon-reload` and
`systemctl restart cairnbook`. The `127.0.0.1` address is the one the shipped unit listens on:

```ini
[Service]
ExecStart=
ExecStart=/usr/local/bin/cairnbook serve --db /var/lib/cairnbook/cairnbook.db --addr 127.0.0.1:8788 --behind-proxy
```

Use the override for this setup only. The flag makes the session cookie `Secure` and the expected origin
`https`, which breaks a plain-HTTP setup such as the SSH tunnel below.

If the proxy is **not on this host**, the server must listen on a non-loopback address
with `--behind-proxy`, and then it needs a key before it starts. Use this order
instead: steps 1 and 2; then step 4 (the key); then install the unit and this
override (`systemctl edit cairnbook`), run `systemctl daemon-reload`, and then
`systemctl restart cairnbook`. Use `restart`, not `start`: `start` does nothing to a unit that
is already running, so the override would not take effect. The `<address>` is the LAN
address the proxy reaches:

```ini
[Service]
ExecStart=
ExecStart=/usr/local/bin/cairnbook serve --db /var/lib/cairnbook/cairnbook.db --addr <address>:8788 --behind-proxy
```

The server then warns on each start that the port must be reachable only from the
proxy. Firewall it to the proxy's address.

Two rules for the proxy:

- **It must not log the `Authorization` header.** That header carries the API key.
  Do not add `$http_authorization` or any header dump to a log format.
- **It must cap the body at 1 MiB** (1048576 bytes), or pass the body through. The
  server caps each call at 1 MiB and refuses more; the proxy is the place to cap
  earlier.

The web UI at `/ui/` adds these things to check. DESIGN.md §5.5 sets each one.

- **Sign-in takes a username and password, or an operator or viewer key.** A user made
  with `cairnbook user add` signs in on the sign-in page with the password (a user made
  with `--generate` must set a new one at the first sign-in). The page's key form posts to its own
  route, `POST /ui/signin/key`, and is kept for a transition until M8. It takes the key
  once, and the browser keeps only a session cookie. An agent key is refused there.
  A viewer key reads every page and is refused every change, so a viewer can look
  but cannot act. A signed-in user changes their own password and makes, lists and revokes
  their own keys at `/ui/account`; a key session can do neither.
- **Behind a proxy the cookie is `Secure`, but only when `--behind-proxy` is given.**
  The server sets the flag from that option, so the cookie is `__Secure-cairnbook_ui`, and
  a browser keeps it only for an https page. The shipped unit does not give the flag, so
  setup (b) adds it: with the same-host override installed in its step 3, or with the override for
  a proxy on another host. Open the UI at the proxy's https
  address. Over plain `http` the browser refuses the cookie, and sign-in does not stick.
- **Rate-limit `POST /ui/signin` and `POST /ui/signin/key` at the proxy or the firewall,
  per client address.** Both forms share one per-address throttle in the server (DESIGN.md
  §5.6.6), which answers `429` before any work once its window is full. A proxy limit
  does not replace it, and the two together cover floods of attempts. A key has 256 random
  bits, so guessing one is not the risk.
- **The proxy must set or overwrite `X-Forwarded-For`, and exactly one proxy may sit in
  front of the server.** With `--behind-proxy` the server counts a password sign-in's
  failures against the **last** `X-Forwarded-For` entry, the one the proxy adds
  (DESIGN.md §5.6.6). The proxy must never pass a client's own `X-Forwarded-For`
  through: it sets the header to the connection's address, or it overwrites what the
  client sent. A proxy that adds no entry makes every client share the proxy's own
  address. With two proxies in front the last entry is the first proxy's address, and
  every client looks like it. Without `--behind-proxy` the server ignores the header and
  uses the connection's address. The nginx and Apache configs below do this, and Caddy
  does it by default (it replaces the header with the client's address unless
  `trusted_proxies` is set; do not set it).

- **The proxy must pass `Host` through unchanged.** The UI refuses a form POST whose
  `Origin` does not match the request's `Host`. A proxy that rewrites `Host` makes
  every sign-in and every form fail, with the message "The form could not be verified."
  The page does not say why. The server's log line names the `Host` and `Origin`
  values, so read that line first. The configs below keep `Host`: Caddy by default,
  nginx with `proxy_set_header Host $http_host`, Apache with `ProxyPreserveHost On`.
  nginx's `$host` is the name without its port, so a server on a port other than
  443 would have every form refused. `$http_host` is the header as the client sent
  it, port included.
- **Cookies are shared across ports on one host name.** The UI's cookie is `cairnbook_ui`
  (`__Secure-cairnbook_ui` over TLS), and browsers do not separate cookies by port. Two
  `cairnbook serve` processes on one host name therefore sign each other out. Run one
  server per host name, or accept that.
- **HSTS comes from the server only when it serves TLS itself on a non-loopback
  address** (setup (a)). Behind a proxy the server sends no `Strict-Transport-Security`.
  Set it in the proxy if you want it. The server also sends none on a loopback address,
  and the reason is in DESIGN.md §5.5. HSTS is scoped to the host name, not the port, so
  a browser that has seen it for `localhost` holds every other port on `localhost` to
  https for a year. A developer with a trusted local certificate would be caught by that.

A hand check of the UI through the Apache site above, with the headers, the cookie and
the exit-check flow, is in [M3-UI-CHECK.md](M3-UI-CHECK.md).

Caddy, with TLS handled by Caddy:

```caddy
cairnbook.example.net {
	reverse_proxy 127.0.0.1:8788
	request_body {
		max_size 1048576
	}
	log {
		output file /var/log/caddy/cairnbook.log
		format filter {
			wrap json
			fields {
				request>headers>Authorization delete
			}
		}
	}
}
```

nginx, with a certificate you supply:

```nginx
server {
    listen 443 ssl;
    server_name cairnbook.example.net;
    ssl_certificate     /etc/ssl/cairnbook/fullchain.pem;
    ssl_certificate_key /etc/ssl/cairnbook/privkey.pem;
    ssl_protocols TLSv1.2 TLSv1.3;
    client_max_body_size 1m;                       # 1 MiB
    access_log /var/log/nginx/cairnbook.access.log;    # the default format logs no Authorization

    location / {
        proxy_pass http://127.0.0.1:8788;
        proxy_set_header Host $http_host;
        proxy_set_header X-Forwarded-Proto https;
        # Set, never append: $proxy_add_x_forwarded_for would keep a client's own value.
        proxy_set_header X-Forwarded-For $remote_addr;
    }
}
```

Apache, with a certificate from `certbot`. Enable the modules first:
`a2enmod proxy proxy_http headers ssl`. Start from a plain HTTP site, and let
`certbot --apache -d cairnbook.example.net` add the TLS site and the redirect to it:

```apache
<VirtualHost *:80>
    ServerName cairnbook.example.net

    ProxyPreserveHost On
    ProxyRequests Off
    ProxyPass        / http://127.0.0.1:8788/
    ProxyPassReverse / http://127.0.0.1:8788/
    RequestHeader set X-Forwarded-Proto "https"
    # Drop a client's own X-Forwarded-For. mod_proxy then adds the connection's address.
    RequestHeader unset X-Forwarded-For
    # 1 MiB. Apache allows no comment at the end of a directive line.
    LimitRequestBody 1048576

    # The combined format logs no Authorization header. Do not add %{Authorization}i.
    ErrorLog  ${APACHE_LOG_DIR}/cairnbook-error.log
    CustomLog ${APACHE_LOG_DIR}/cairnbook-access.log combined
</VirtualHost>
```

`certbot` copies these lines into a new `*:443` site. `cairnbook` needs no restart when the
certificate renews, because it does not hold the certificate. The live run was on
Ubuntu 24.04; the Apache version was not recorded. `cairnbook` ran as the systemd unit on
`127.0.0.1:8788`, behind Apache on the same host, and the site was set up with
`certbot --apache`. `certbot` reported a certificate and said it had set up automatic
renewal. That certbot renews the certificate and reloads Apache by itself is how
certbot works; the run did not observe a renewal. `cairnbook doctor` on a second machine
passed every check over `https`.

On the server itself, a `curl` of the public `https://` name timed out, while the second
machine reached it. The cause was not diagnosed. Check `/healthz` from another machine.
A host behind NAT often cannot reach its own public address; NAT is a possible cause,
not a confirmed one. The `curl --resolve` check in step 1.4 of [M2-LIVE-RUN.md](M2-LIVE-RUN.md)
tests the proxy from the server without its public address. It applies only when the
proxy is on the same host as the server.

With a local proxy, the server logs `tls=false`. That is expected. Caddy's automatic
certificates need a public DNS name and open ports 80 and 443; for a server without
one, see [A server with no public DNS name](#a-server-with-no-public-dns-name).

### Why the order matters

These are the server's own refusals. The documents follow them; they are not
settings to work around.

| If you do this first | The server or the command says | Because |
|---|---|---|
| Start a non-loopback server with no key | `the address is not loopback, so it needs at least one active API key` | A network-reachable server with no key would have nothing to check calls against (`RequireKeys`). `Restart=on-failure` then loops on it. |
| Start a non-loopback server with no TLS files and no `--behind-proxy` | `the address is not loopback, so it needs TLS` | Keys would cross the network in the clear (`RequireTransport`). |
| `key add` before `/var/lib/cairnbook` exists | an error ending `open <directory>/: no such file or directory` | `key add` creates the database file, not its directory. |
| `install ... -g cairnbook` before the user exists | `install: invalid group 'cairnbook'` | The group is made with the user. |

A loopback server may start with no key, which is why setup (b) with a local proxy
can start first.

## A server with no public DNS name

Caddy's automatic TLS needs a public name; a home or office server often has none.
`cairnbook` has no flag to skip certificate checks, and no flag for a private CA. It
trusts the operating system's certificate roots, and nothing else. Two routes work.

**An SSH tunnel.** The server stays on loopback (the default unit, setup (b) steps 1
to 4, with no proxy), and the client reaches it through SSH. The tunnel encrypts the
traffic, and the client sees a loopback address, so no certificate is needed. On the
client, keep it running while you work:

```bash
ssh -N -o ExitOnForwardFailure=yes -L 8788:127.0.0.1:8788 you@server
```

Set `server = "http://127.0.0.1:8788"` in `.cairnbook.toml`. Plain `http` to a loopback
address is not warned about by `cairnbook doctor`: it warns only for a host that is not
loopback. The tunnel must be up whenever Claude Code runs. If port 8788 is taken on the
client, use another local port, such as `-L 18788:127.0.0.1:8788`, and put the same port
in `.cairnbook.toml`.

**A private CA the client trusts.** Make a CA, issue the server a certificate whose
subject alternative name is the name or address clients use, use it in setup (a) or in
the proxy, and install the CA certificate in each client's operating system trust store.
On macOS, `sudo security add-trusted-cert -d -r trustRoot -k /Library/Keychains/System.keychain ca.pem`.
On Debian or Ubuntu, copy it to `/usr/local/share/ca-certificates/cairnbook-ca.crt` and run
`sudo update-ca-certificates`. Then use `https://` in `.cairnbook.toml`. A client that does
not trust the CA fails the connection, and that is the correct result: do not look for
a way round it. These commands are given from the platforms' documentation and have not
been run for this project.

## The service user and state directory

The service user owns the database and runs the service. The state directory,
`/var/lib/cairnbook`, is mode 0700 and owned by that user, so nothing else on the host reads
the database. The server creates the database there at mode 0600. The commands are in
the numbered orders above. The unit's `StateDirectory=cairnbook` makes the directory too,
but only once the unit starts, which is too late for the first `key add` and too late
for a non-loopback server that needs that key to start. That is why the directory is
made by hand first.

## The systemd unit

The unit is installed in the numbered orders above. It is
[docs/deploy/cairnbook.service](deploy/cairnbook.service):

```ini
[Unit]
Description=Cairnbook memory server
Documentation=https://github.com/djm56/cairnbook/blob/main/docs/DEPLOY.md
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
User=cairnbook
Group=cairnbook
ExecStart=/usr/local/bin/cairnbook serve --db /var/lib/cairnbook/cairnbook.db --addr 127.0.0.1:8788
# Once the backup folder exists and the backup cron has run (DEPLOY.md, Backup), use this line
# instead, so /readyz and the dashboard watch the newest copy (DEPLOY.md, "Readiness and warnings"):
# ExecStart=/usr/local/bin/cairnbook serve --db /var/lib/cairnbook/cairnbook.db --addr 127.0.0.1:8788 --backup-dir /var/backups/cairnbook
Restart=on-failure
RestartSec=5

StateDirectory=cairnbook
StateDirectoryMode=0700
WorkingDirectory=/var/lib/cairnbook
UMask=0077

NoNewPrivileges=yes
ProtectSystem=strict
ProtectHome=yes
ReadWritePaths=/var/lib/cairnbook
PrivateTmp=yes
PrivateDevices=yes
ProtectKernelTunables=yes
ProtectKernelModules=yes
ProtectControlGroups=yes
ProtectClock=yes
ProtectHostname=yes
RestrictAddressFamilies=AF_UNIX AF_INET AF_INET6
RestrictNamespaces=yes
RestrictRealtime=yes
RestrictSUIDSGID=yes
LockPersonality=yes
SystemCallArchitectures=native
CapabilityBoundingSet=
AmbientCapabilities=

[Install]
WantedBy=multi-user.target
```

**The unit was started under systemd in the M2 live run.** On 2026-11-02, on Ubuntu 24.04,
it was installed from `cairnbook` `c4e9444` and started with `systemctl enable --now cairnbook`,
and `systemctl status` showed `active (running)`. `systemd-analyze verify` printed
nothing. `systemd-analyze security` gave a score of 3.2 for the unit, which the tool
marks OK. Run the same three checks on your own host:

```bash
systemd-analyze verify /etc/systemd/system/cairnbook.service
systemctl status cairnbook
systemd-analyze security cairnbook
```

`ReadWritePaths=` repeats what `StateDirectory=` already grants under
`ProtectSystem=strict`. It is kept on purpose, so the unit still works if
`StateDirectory=` is removed.

The unit holds no secrets. Keys are not in it, and clients send them. The state
directory is the only path the service may write. `Restart=on-failure` restarts a
crash, and a clean stop stays stopped.

Logs go to the journal: `journalctl -u cairnbook`, as root or as a member of the
`systemd-journal` group. The server logs the method, the route path and the cause of
each internal failure. It never logs a header, a body or a key.

The time on each log line is UTC, as `cairnbook export` and `cairnbook key list` print theirs, so
the lines line up with those without a conversion (#137).

The `listening` line's `active_keys` is the count of keys that were active when the server
started. A key added while the server runs is not in that count, so the line can read
`active_keys=0` while a key exists. To see the keys as they are now, run
`cairnbook key list` (#138).

## Keys

Keys are made in the server's database, as the service user, so the file stays owned by
`cairnbook`. Give `--db` the same path the unit uses. The first key, `ops`, is made in the
numbered order of your setup, before the server starts; a name is never reused, so
later keys take other names. `key add` needs the state directory to exist already (it
creates the database file, not the directory):

```bash
sudo -u cairnbook /usr/local/bin/cairnbook key add --db /var/lib/cairnbook/cairnbook.db --name laptop-claude --scope agent
sudo -u cairnbook /usr/local/bin/cairnbook key list --db /var/lib/cairnbook/cairnbook.db
```

`key add`, `key list`, `key revoke`, `user add`, `user list`, `user unlock` and
`user reset-password` open the database with the same migrator as `serve`. A newer
binary therefore upgrades an older database when you run any of them, even `key list`
and `user list`, which only read. Only `backup` opens a database without migrating it.
`restore` checks the backup without migrating it, then migrates the copy it places to the
schema of the binary that runs it, so run a rollback restore with the old binary (see
"The old binary runs the restore" below). Run the other commands with the new binary only once you are ready to
upgrade, and take the backup first ([Upgrade](#upgrade)).

`--scope` is `operator` for decisions and ratification, `agent` for the MCP tools, or
`viewer` for read-only access. `key add` prints the key once, on stdout. Copy it then,
to the place the client needs it. It is shown once and never again: the database keeps
only a hash. A key that was lost is replaced: make the new key first, then revoke the old
one. Revoke last. A server that listens beyond loopback refuses to start with no active
key, so revoking the only key and then restarting the service leaves it failing, and
`Restart=on-failure` keeps retrying:

```bash
sudo -u cairnbook /usr/local/bin/cairnbook key add --db /var/lib/cairnbook/cairnbook.db --name laptop-claude-2 --scope agent
sudo -u cairnbook /usr/local/bin/cairnbook key revoke --db /var/lib/cairnbook/cairnbook.db --name laptop-claude
```

A key looks like `cairnbook_<your-key>`. A key issued before the rename starts with
`cairn_` instead, and works the same. Never paste a real key into a file that is
committed, a ticket, or a chat.

Once a user exists, `key add` needs `--owner <username>`, and the scope must be one the
owner's role allows (an admin or operator may own any scope; a viewer owns `viewer` keys
only).

`key add` and `user add` create the database when it is absent, and say so on stderr. A
refusal only the database can judge, such as an unknown `--owner` or a scope the owner's
role does not allow, can leave that new, empty database file behind; the message names it,
and it can be removed if the database was not wanted. `user add` checks the name, the
password and the role before it opens the database, so a bad one of those leaves no file.

## Users

Users are made with commands on the server host, against the same database as the keys
(`--db`), as the service user. They are not reachable over the network. A password is never
a flag: `--password-stdin` reads one line piped in on standard input (it refuses a terminal, so
a password is never shown as it is typed), and `--generate` makes a
one-time password that is printed once, on stdout, and must be changed at the first sign-in.

```bash
sudo -u cairnbook /usr/local/bin/cairnbook user add ana --db /var/lib/cairnbook/cairnbook.db --admin --generate
sudo -u cairnbook /usr/local/bin/cairnbook user list --db /var/lib/cairnbook/cairnbook.db
sudo -u cairnbook /usr/local/bin/cairnbook user unlock ana --db /var/lib/cairnbook/cairnbook.db
sudo -u cairnbook /usr/local/bin/cairnbook user reset-password ana --db /var/lib/cairnbook/cairnbook.db
```

`user add --admin` gives the new admin every key that has no owner, in the same transaction.
`user unlock` clears the timed lock only; a hold is lifted by `user reset-password`, which
also ends the user's sessions. Password sign-in is on in the server (phase C of M6.6), so
the accounts these commands make can sign in on the web.

**The name `ai-review` is reserved.** No new user or key can be named `ai-review`, in any
case (`AI-Review` counts), and no write may name it as its agent. A user or key that was
given the name before this release is not removed or changed, but it can no longer make an
operator call: every learning decision, ratify, retire, reaffirm and settings change made
under it is refused, and the error asks for another name, which the account cannot give
itself. Before you upgrade, look for the name on the Users and Keys pages (or with `user list` and
`key list`). If one has it, make a new user or key with another name, give it the same role
or scope, and remove the old one (disable the user, revoke the key). No migration changes
these rows.

## Backup

`cairnbook backup` makes a consistent copy while the server runs. Schedule it with cron, as
the service user. Write the backups to a directory only that user can read:

```bash
install -d -m 0700 -o cairnbook -g cairnbook /var/backups/cairnbook
```

`/etc/cron.d/cairnbook-backup`:

```cron
30 2 * * * cairnbook /usr/local/bin/cairnbook backup --db /var/lib/cairnbook/cairnbook.db "/var/backups/cairnbook/cairnbook-$(date -u +\%Y\%m\%dT\%H\%M\%SZ).db"
```

`backup` makes each copy in a directory of its own beside the output, then gives it the
output's name by a hard link. A link already at that name, even one that points nowhere,
is refused, and nothing is written through it (#129). Keep the backup directory 0700 and
owned by `cairnbook` anyway: the copies are then readable by that user only, and no other user
can rename the directory `backup` is working in. Do not point backups at a shared
directory such as `/tmp`, where another user could. The output directory must not be
writable by other users: the copy is written by name while it is made, so a user who
could write there could redirect it for the length of the copy. If the staging name is swapped during the
copy, the backup is refused and nothing at that name is removed, so the directory the backup
made, emptied first, can be left beside the output renamed by whoever swapped it, a symlink
can stay at the staging name, and the copy may be in the other directory it was redirected
to, owner-only but a full database copy. The operator may remove an empty `.cairnbook-backup-*`
directory after checking.

Each copy is new and owner-only, and `backup` refuses an existing name, so a run
never overwrites one. `backup` needs a filesystem that supports hard links, and fails
with a message saying so on one that does not. A killed backup can leave a hidden
`.cairnbook-backup-*` directory beside the output, with a partial copy. Check it, then
remove it by hand; `backup` does not remove it on the next run. Check that
a copy restores: restore one to a scratch path on another host, not over the live
database. The [restore drill](#restore-drill) is the procedure, and [Off-site
copy](#off-site-copy) sends the copies off the machine.

Keep the encryption key file (see [Provider key](#provider-key)) apart from these copies, and out
of the same folder or bucket. A restore drill on another host, which has no key file, logs the
`needs_key` warning once a provider key is stored; that is expected.

### Pruning old copies

Nothing but `cairnbook backup prune` deletes old copies, and nothing runs it for you. The
server does not run it: the unit cannot write to the backup folder. Run it as the service
user, from cron or a timer, after the backup:

```cron
45 2 * * * cairnbook /usr/local/bin/cairnbook backup prune --apply /var/backups/cairnbook
```

Add that line to `/etc/cron.d/cairnbook-backup`, under the backup line. **Run the dry run
by hand first, and read it:**

```bash
sudo -u cairnbook /usr/local/bin/cairnbook backup prune /var/backups/cairnbook
```

Without `--apply` it deletes nothing. It lists each copy as `KEEP` or `DELETE` with the reason,
and says how many files `--apply` would delete.

- **What it keeps.** The newest copy of each of the 7 most recent days, 4 most recent weeks
  and 6 most recent months that have copies (days are UTC, weeks are ISO weeks), and always
  the newest copy overall. Change the counts with `--keep-daily`, `--keep-weekly` and
  `--keep-monthly`. They may be 0 one at a time, never all three.
- **What it touches.** Only regular files named exactly `cairnbook-YYYYMMDDTHHMMSSZ.db`, the
  name the cron line above makes. The time is read from the name, not from the file's
  modification time. A symbolic link, a folder (the `.cairnbook-backup-*` staging folders
  included), a `-wal` or `-shm` file and any other name are left alone and counted in the
  summary. **`pre-upgrade-*` copies are not pruned.** Remove them by hand when an upgrade has
  checked out.
- **Before it deletes anything.** It opens the newest copy and runs `PRAGMA integrity_check`
  on it. If that fails it deletes nothing, names the file and exits 1, in a dry run too. It
  also refuses a folder that the running user does not own, or that group or others can write
  to, because a delete by name in such a folder can be redirected: keep the folder 0700, as
  above. Each delete is checked again just before it is made, and a copy that has changed in
  the meantime is left alone.
- **Exit codes.** 0 when it ran, 1 when it refused or a delete failed, 2 for a usage error.

The prune only judges the newest copy. It does not prove that an older copy restores, so keep
the restore check above.

### Looking at the database

`cairnbook db status` reports on the live database and never changes the database file. Run it as the service
user, so that any file SQLite makes beside the database belongs to the user the server runs
as; it refuses a database file the running user does not own, so a run as root is refused:

```bash
sudo -u cairnbook /usr/local/bin/cairnbook db status --db /var/lib/cairnbook/cairnbook.db
```

It shows the file size, the `-wal` size (or `none`), the page size, page count and free pages,
the schema version, and for every table its row count and oldest row (the earliest creation
time; `—` for a table with none). FTS5 tables, their shadow tables and `sqlite_` tables are
left out, and the last line says so. It never checkpoints, vacuums or changes the file. With
the server running it reads through the `-wal`, so it counts commits not yet checkpointed.
With the server stopped, so that no `-wal` or `-shm` sits beside the file, it reads the file
alone and creates nothing. With the server running, a run creates no file and changes neither
the `.db` nor the `-wal` (the `-shm` holds the readers' marks and may change). Only if one of
the `-wal` and `-shm` is there without the other, as a crashed server can leave it, does the run
create the missing one and leave it behind; the `.db` is still unchanged. Point `--db` at the
database file itself.

It exits 1 on a refusal or a failure, and then prints no table report. The common reasons:

- `--db`, or its `-wal` or `-shm`, is a symbolic link, or `--db` is not a regular file.
- the file has more than one hard link. It is refused at every name, since the count belongs to
  the file, the server's own path included. Keep the path the server is started with (the `--db`
  in its unit or service file) and remove the other names; never remove the server's own path,
  or the running server loses its database. `find <folder> -samefile <db>` lists the names in a
  folder.
- the file is not owned by the running user (run it as the service user, not as root).
- the file is missing, is not a Cairnbook database, or has a newer schema than this build.
- the path is one `db status` does not take: it holds a `?`, or is `:memory:` or a `file:` URI.
- the run was disturbed, and the message says "changed during the run" or "replaced during the
  run": a server started and made a `-wal` or `-shm` while it read the file alone, the file looked
  written (a different size, modification time or change time), the file was replaced, or a hard
  link appeared. Run it again.
- any other failure to open or read the file: a malformed database, an I/O error, a busy lock.

It also exits 1 if the report cannot be written to its output, in which case part of it may
already have been printed.

Exit codes: 0 done, 1 refused or failed, 2 usage.

## Redacting a secret

An admin can replace a leaked secret, such as a key or a password an agent wrote into a task, a
note or an event, with `[redacted]`. It is a page of the web UI, **Admin > Redact**
(`/ui/admin/redact`), for an admin signed in with a password; a key of any scope is refused.
Nothing in the CLI does it.

1. **Find.** Type the text and press Find. The search is exact (capital letters count), at least 4
   characters, over what agents and operators wrote: tasks, events, learnings and their decision
   notes, notes, directives, lessons, mistakes, steps, criteria, key files, recommendations,
   directive proposals and the summary of a task review (`reviews.summary`; the operator decided
   on 2026-12-24 that redact covers it). Each place that holds it is listed with the project and a few words
   around the text. The text goes in the body of a POST: it is in no address, and the page is not
   kept by the browser.
2. **Redact.** Tick the places and press the button. In each, the text becomes `[redacted]`; a
   learning's decision note becomes `[redacted]` whole. The row and its id stay. One apply takes
   the rows of at most 100 of the searched tables, and stops writing after about 3 seconds (a
   large file is slower, because each changed row of an indexed table rescans the search
   index); the page then says how many places it did not reach, and lists them again: press
   the button again until none is left. At 35 MB, a changed row took about 17 to 20 ms; at 111 MB
   about three times that.
3. **Read the answer.** It says how many fields changed, and whether the write-ahead log was
   emptied. If it says the database was in use, press *Empty the log again* when the server is
   quiet: until then the old text may still be in the `-wal` file.

What it changes, so that nothing surprises you:

- The audit trail (Admin > Audit trail) gets one `text.redact` row for each changed field. It
  names the table, the row and the column, never the text.
- **Event data and other JSON.** Text inside an event's `data` is replaced inside the JSON, and the
  value is written out again: object keys come out in sorted order, spaces between tokens are
  dropped, an invalid UTF-8 byte becomes U+FFFD, and a number, `true`, `false` or `null` that holds
  the text becomes the string `[redacted]`. A field whose JSON names one key twice is written out
  token by token instead: both keys stay, in the order written (nothing is sorted), so a secret in
  either of them is replaced. A field where the text runs across a quote, a bracket or a colon is
  refused with its table, row and column named, and nothing is written; the page then shows the
  search again with your boxes as you left them and the refused field unticked, so press the
  button again for the rest. For the refused field, redact a shorter piece of the text that sits
  inside one value (for a text that ends in the middle of a quote, the part before or after it).
  A secret made only of JSON punctuation (quotes, colons, brackets) cannot be split that way, so
  the application has no route for it: the remedy is a direct edit of the database with the server
  stopped, after a backup.
- **Several lines and line breaks.** The text may be several lines (a private key): the box is a
  textarea of up to 4096 bytes. A multi-line text is matched with its line breaks as CRLF, as LF
  or as a lone CR, whichever the stored value holds. A stored value that mixes styles inside the
  one secret (some breaks LF, some CRLF) is **not** matched, and the page can say that no field
  holds it while it is stored: search for a part that sits on one line. A text of any length can be
  refused with "the marker would leave it in place", with nothing written, when the end of
  `[redacted]` plus the text that follows it in the stored value would make the text again;
  redact a shorter part of it.
- **Old backups still hold the text.** A backup made before the redact, every `pre-upgrade-*`
  copy, and the copy the compaction below makes (`compact-<stamp>.db`) hold the secret. **Do not
  delete them yet**: until a clean backup made after the redact has been checked, sent off-site
  and restored in a drill, they may be the only copies you have. [Old backups and
  redaction](#old-backups-and-redaction) is the one procedure; it says when, and in what order,
  to delete them. A restore of such a backup brings the text back, and it is not redacted again
  until you run the redact again.
- **The file itself.** From migration 0013 on, deletes and updates overwrite what they free
  (`PRAGMA secure_delete` on every connection, and the search index's own `secure-delete`
  option), and the upgrade rebuilds the search index and empties the `-wal`. A database that
  was in use before the upgrade can still hold the secret in free pages that it left behind,
  which only a compaction removes (below).

### Compacting a database that was in use before the upgrade

The redact, the index and the log are clean after the upgrade. What is not clean is free space
in the file that held text from before the upgrade: no setting can overwrite what was freed
before it was on. A backup (it is written with `VACUUM INTO`, which copies no free pages),
restored as the live file, replaces that file by one with none. It was measured in
`internal/store/redact_upgrade_test.go` on a v12 file upgraded to this version: without the
step the live `.db` still held the secret after a redact (the test logs it, and the backup made
after it was clean); with the step, neither the `.db`, the `-wal` nor a backup made afterwards held
it. Run it once, after the upgrade, before the first redact.

**Before you start, pause any `/healthz` and `/readyz` monitors** (Uptime Kuma, for example). The
compaction stops the server, so both answers fail until it is started again, and a monitor left on
will raise an alarm.

Run these two lines together. In the second, each command runs only if the one before it worked, so
a failed backup stops the chain before the listing. If it does, the server is stopped: start it
again with `systemctl start cairnbook`, and find the cause before you retry.

```bash
STAMP=$(date -u +%Y%m%dT%H%M%SZ)
systemctl stop cairnbook && sudo -u cairnbook /usr/local/bin/cairnbook backup --db /var/lib/cairnbook/cairnbook.db /var/backups/cairnbook/compact-$STAMP.db && ls -l /var/backups/cairnbook/compact-$STAMP.db
```

Check that `ls -l` shows the file. Its size need not be near that of the database: `backup`
writes a `VACUUM INTO` copy, which has no free pages, so a database with a lot of free space gives a
much smaller copy (a copy of a database with a large `-wal` can be larger than the `.db` file
alone). No file, or a file of zero bytes, is a failure. Then run the restore **on
its own**, in the same shell (so `$STAMP` is still set):

```bash
sudo -u cairnbook /usr/local/bin/cairnbook restore --db /var/lib/cairnbook/cairnbook.db /var/backups/cairnbook/compact-$STAMP.db
```

The restore verifies the backup, tells you which file it will move aside, and then waits with
`To confirm, type the database path exactly as given:`. **Answer that prompt: type
`/var/lib/cairnbook/cairnbook.db` and press Enter.** Do not paste further commands under it. The
restore reads one line as the answer. An empty line or the end of the input is refused with "no
confirmation was given"; any other line that is not the path is refused with "the path typed does
not match". Either way it moves nothing. If that happens, run the restore again. It has changed
nothing, except that the `-wal` may have been folded into the database, which alters no data.

When the restore has printed what it moved, start the server:

```bash
systemctl start cairnbook
```

Then check `/readyz` (and `/healthz`) answers, and turn the monitors back on.

The restore moves the old file aside as `cairnbook.db.pre-restore-<UTC time>`. **That file holds the
old text, and so does `compact-$STAMP.db`.** Keep both, private, until the
[Old backups and redaction](#old-backups-and-redaction) procedure says to delete them (retire
step 5, after the restore drill of a clean off-site copy has passed). Free space for
the step: the size of the database, twice (the backup and the restored copy), until you delete the
two. Deleting a file does not overwrite its blocks on the disk: that is the file system's business,
and this procedure does not reach it. Run the restore from an interactive shell, as above.

**Watch the free space.** `cairnbook.db.pre-restore-<UTC time>` stays in `/var/lib/cairnbook`, on the
database's own file system, until retire step 5, and `compact-$STAMP.db` takes room too when
`/var/backups` is on the same file system. On a tight disk that can take the free space under
`--disk-min-free` (default `1GiB`), which raises the dashboard warning "Disk space is low." and makes
`/readyz` answer 503 (see [Readiness and warnings](#readiness-and-warnings)). Check `df -h
/var/lib/cairnbook` before you start.

## Readiness and warnings

`/healthz` answers whether the process is alive and touches nothing. `/readyz` answers whether the
server can do its job, and a monitor such as Uptime Kuma can watch it. It needs no key and is read
only. It runs three checks and caches the result for 30 seconds, so a monitor that polls often costs
one database read, one folder listing and one disk check each half minute:

| Check | Fails when | Flag |
|-------|------------|------|
| `database` | a short read of the database fails or takes over 5 seconds | none |
| `backup` | the newest `cairnbook-YYYYMMDDTHHMMSSZ.db` in the backup folder is older than the limit, there is none, or the folder cannot be read | `--backup-dir <folder>`, `--backup-max-age` (default `36h`) |
| `disk` | the free space on the database's disk is under the floor | `--disk-min-free` (default `1GiB`; `0` turns it off, and the check then shows `not_configured`) |

Each probe (the database read, the backup folder, the disk, and the sizes of the database files) is
given 5 seconds. Storage that has stalled, or a folder on a dead network mount, can hang for longer and
cannot be cancelled, so a probe of a check (the first three) that does not answer fails its check at
5 seconds, and while it is still out the server starts no other and reports the check as failed.
`/readyz` then answers 503, so a monitor sees it. The sizes are not a check: a stat that hangs only
leaves the sizes on Admin > System unknown, and does not fail readiness. A probe that panics is
recovered, writes one line to the server log (the check and what it panicked with), and fails its check. The request that starts a refresh waits for it, up to about 5 seconds. A page or `/readyz` that
arrives during the refresh is given the last results, as long as they are under 40 seconds old (the 30 second cache time plus two 5 second probe limits),
and "not ready" after that, so a slow mount does not hold up every dashboard and an old "ready" is
never served for a stuck run. That "not ready" answer fails the `database` check, and fails `backup`
and `disk` too when they were measured; a check that is `not_configured` or `unknown` keeps that state,
so a server with no backup folder never shows a backup warning.

The `backup` check is `not_configured` unless `--backup-dir` is given, and then it does not fail
readiness. The `disk` check is `unknown` on a system where free space is not read (Windows, NetBSD),
and then it does not fail readiness either. The server only reads the backup folder. It never writes
to it. The defaults: 36 hours is a daily backup plus half a day of slack for a late run, so a
night that is missed raises the alarm by the middle of the next day; 1 GiB is a flat floor that leaves room for the `-wal` and for a backup copy,
and is easy to read in an alert. A larger database may want a larger floor, for example
`--disk-min-free 5GiB`.

`/readyz` answers 200 `{"status":"ready"}`, or 503 `{"status":"not_ready"}`, and nothing else (when
the results are overdue, it is 503). The body names no check and gives no check's state, and holds no
path, size, time, version or error text. Each check is `ok`, `fail`, `not_configured` or `unknown`,
and only `fail` makes it 503; the state of each check is on the dashboard and on Admin > System, and
only an admin sees the reason. The path is open to anyone who can
reach the server, so behind a proxy it is public unless the proxy hides it. Hide it (for example, a
`location = /readyz { return 404; }` in nginx) and poll the loopback address `127.0.0.1:8788` from the
same host if you want it private.

To watch the newest backup, add `--backup-dir /var/backups/cairnbook` to the unit's `ExecStart` once
the folder exists and the cron line in [Backup](#backup) has run once. In the shipped unit it is a commented line:
change which `ExecStart` line is active. An override such as the setup (a) or (b) one **replaces**
`ExecStart`, so it must carry the flag too, or the backup check goes back to `not_configured` without
a warning:

```ini
[Service]
ExecStart=
ExecStart=/usr/local/bin/cairnbook serve --db /var/lib/cairnbook/cairnbook.db --addr 127.0.0.1:8788 --behind-proxy --backup-dir /var/backups/cairnbook
```

Then `systemctl daemon-reload` and `systemctl restart cairnbook`.

**The folder's permissions.** The service user (`cairnbook`) must be able to list the folder and read
the modification time of a copy. The 0700 folder owned by `cairnbook` that the Backup section makes is
enough. `ProtectSystem=strict` makes the file system read-only for the service but does not hide it, so
no `ReadWritePaths=` or other unit change is needed, and none is made for a folder outside `/home`.
`ProtectHome=yes` does hide `/home`, so a backup folder under `/home` is unreadable to the service and
the check fails with "could not be read". Keep the folder under `/var/backups`. This reasoning is from
the unit's settings; it was **not tested on a real unit in this build**, so after you add the flag,
check that `systemctl restart cairnbook` is followed by `curl -s http://127.0.0.1:8788/readyz` showing
`{"status":"ready"}`, and that the backup check reads `ok` on Admin > System (the answer of `/readyz` holds no check
state, so it cannot tell a working backup check from one that is `not_configured`).

**Uptime Kuma.** Add an HTTP(s) monitor for `https://<host>/readyz` (or the loopback address from the
host). The default accepted status codes, 200 to 299, are right: a failed check answers 503 and marks
the monitor down. To make a stricter check, add the keyword `"status":"ready"`, which the body of a ready server holds and
`{"status":"not_ready"}` does not. The monitor sees the status, not which check failed: open Admin > System for that. A polling interval of
60 seconds is enough, since the server holds a result for 30. Keep a monitor on `/healthz` as well: it
tells you the process is up when `/readyz` says it is not ready.

**On the dashboard and Admin > System.** Every signed-in user sees one warning for each failed check:
"The last good backup is too old or missing.", "Disk space is low." and "The database could not be
read." An admin also sees the reason and a link to **Admin > System**, a read-only page that shows the
version, the backend (`sqlite`, which is server configuration and not a switch), the sizes of the
database file and its `-wal`, the time and age of the last backup, the free disk space and each
check with its reason. The page and the warnings are as old as the cached result, up to 30 seconds.

## Add-ons

An add-on is a feature compiled into the server and switched on by an admin, off until then. **Admin >
Add-ons** (`/ui/admin/addons`) lists each add-on built into the binary with
its description, whether it makes network calls, its background job, an on and off switch, and a form for
its settings if it has any. Only an admin signed in with a password can open it or change anything: an API
key of any scope is refused. Every change is a row in the audit trail (Admin > Audit trail) that holds the
add-on's key (its short identifier) and never a setting's value. Turning an add-on off stores the switch
and keeps its settings and data. A job is started only while its add-on is active, so turning one off
stops later starts, and a run already under way is cancelled within about 30 seconds (its context ends,
and the run is recorded as `canceled`, not as a failure).

**One add-on is built in: the AI review.** The page lists it, off. In this version it is the switch, its
settings and its provider key, and **a background job, "Review run", that calls the AI provider once for each
opted-in project every N hours while the add-on is on and active** (see the paragraph on the AI review's run
below). It only suggests; it changes no learning's status. Its card has a **Test connection** button (see step 5
of the set-up below); "Run now" comes in a later version of M6.8. Migration 0015 (the `addons` table) came with the registry, and like the migrations after it,
it cannot be undone by running the old binary: going back means restoring the backup taken before the upgrade
([Upgrade](#upgrade)). A build with no add-on shows "No add-ons are built in yet".

**Set up the AI review.** Do these in order. **No learning or project data is sent until the add-on is on,
a project is ticked, a model is named and, for a provider that is not on this machine or an allowed range, a key is
stored.** Test the connection with no project ticked, and tick projects last: a run with no project ticked makes no
call. The only call you can cause before then is the test call, which carries a fixed short prompt, the model name, a reply limit
of 8 tokens and, when a key is stored, the key in its auth header, and no learning, project data or other setting.

1. **Make the encryption key file first** ([Provider key](#provider-key)). Without it the page cannot store a
   provider key and says so.
2. Open **Admin > Add-ons** as an admin signed in with a password. Under **Settings** on the AI review card: choose the provider type (`anthropic`, or `openai-compatible` for a gateway or a local server
   such as Ollama), the **base URL** (https; plain http is accepted only to this machine, `localhost`, `127.0.0.1`
   or `::1`, or to a private address written as numbers, such as `http://192.168.1.10:11434`, that is inside one of
   the allowed ranges below saved in the same form; a private host given by name is not accepted over http; no user
   name, query or fragment), and the **model**. The **schedule** is either `every-hours` (the
   default: every N hours after the last run ended, N from 1 to 720, default 24) or `daily` (once a day at a
   **daily time** written `HH:MM`, 00:00 to 23:59, in a named **time zone**, default `03:00` and `UTC`). Only the
   fields of the chosen schedule are used, but every field is checked when you save. The zone is a name from the time zone
   database, written Area/Location, or `UTC`; the server carries its own copy, so it needs no zoneinfo files on
   the host. A daily time that a clock change skips runs once, when the clock jumps, and one that the clock shows twice
   runs once. The review run reads the saved schedule each time the scheduler decides when to run next. The limits default to 50 learnings, 3 new
   directive proposals and 200,000 tokens a run (the least the form takes is 10,000; the range is 10,000 to 10,000,000. One call with one
   learning needs about 6,750 counted at its worst case, and a run whose limit is too low for its first call sends
   nothing and stops with `token_limit`. A value saved under an earlier build's minimum (1,000, and then 5,000) is
   still used as saved, not refused when it is read: the least call, a small learning with no directive, needs 6,745
   tokens, so a saved value of about 6,800 or more may still send calls, and the form refuses the old value on your
   next save until you raise it to the current minimum), and **100 cents a day and 1,000 cents a month** ($1 and $10, in
   US cents). **Allowed private address ranges** are empty by default; add one only for a provider on your own
   network, each inside 10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16, 100.64.0.0/10 or fc00::/7, separated by commas
   (link-local and cloud-metadata addresses are never reachable, whatever is listed). Every value is checked by the
   server when you save; a refused form saves nothing. **Save the base URL (and the allowed ranges it depends
   on) before you store the key:** changing the base URL later removes the stored key (see below), so the key
   would have to be entered again.
3. **Store the provider key.** On the AI review card, under **Provider key**, type the key into the
   password field and press **Store key**. The page then shows `set` and the last four characters (for a key of
   16 characters or more), and never the key. **Replace key** stores a new one; **Remove key** deletes it. If you
   change the base URL afterwards, the stored key is removed and you must enter it again. The state `needs_key`
   means a key is stored that this server cannot open (the encryption key is missing or not the one it was
   sealed under): the add-on shows "on, not active: needs key" until you store the key again.
4. Turn the add-on on with **Turn on**, with **no project ticked yet**. The card shows **on, active** when it may
   run. It shows **on, not active: needs key** when the stored key cannot be opened. With no project ticked a run
   makes no call, so turning it on here sends nothing.
5. **Press Test connection** (on the card, once the add-on is on and active; the test makes no call while it is
   off, as for a run, so it cannot be pressed before this step). The server makes one small call to
   the provider with the saved provider type, base URL, model and stored key, and the card shows **ok** with the
   model name and the time it took, or one of these, in the server's own words: **unauthorised** (the provider
   answered 401 or 403), **not found or bad model** (400, 404 or 422: usually a wrong base URL or model name, but a
   400 can also mean a problem with the provider account, such as too little credit), **a required header is missing** (a
   400 whose error names a missing header: for OpenCode Go, turn on the OpenCode session header setting, with
   the openai-compatible provider type, see the OpenCode Go paragraph below step 6), **rate limited or unavailable** (429 or
   503, with the wait the provider asked for when it sent one), **address refused** (the outbound rules did not
   let the server call that address: check the base URL and the allowed ranges), **no answer** (no connection,
   a timeout or a redirect), **bad reply**, or **the provider answered HTTP nnn**. With no key stored it makes no
   call and says so, unless the base URL is a local server (the same rule the run uses). It sends a fixed one-line
   prompt and asks for a reply of 8 tokens. Apart from the stored key in its auth header, the only saved setting that
   goes in the call is the model name: **no learning, project data or other setting leaves the server**. The call
   also sends two headers of the server's own: `User-Agent: cairnbook/<version>` and, only when the OpenCode
   session header setting is on with the openai-compatible provider type, `x-opencode-session` with a random id
   made for the test (see the OpenCode Go paragraph below step 6). The
   test is not added to the run's cost figures (it is a few tokens), and it is held to one at a time with about
   ten seconds between tests. The test gives up after 15 seconds, well inside the server's 30 second limit for a
   page, so a **no answer** result can still be shown. The answer is the page itself: if you reload it, the
   browser asks before it sends the test again, and a second call goes out only once the ten seconds have passed.
   The provider's own error text is never shown, and neither is the key; the
   server log gets one line with the add-on, the result and the time taken. An add-on that is off, or forced
   off, makes no call, as for a run.
6. **Choose the projects, last.** Each project is off until you tick it, and a project made later starts off.
   **Select all projects and save** ticks every project that is not archived and saves the form. Read the notice on
   the page first. When a project is opted in, the review would send that project's **learnings** (title, body,
   target, rationale and example) and the **close records** of its tasks, with the directives in force and similar
   learnings it finds, to the provider you set. **The run also sends the text of the directives that are due for
   review** (its title, the rule, when it applies, the rationale, the reviewer check, the example, the scope, the
   agent name of an agent directive and the review date). Each call also sends, as context to merge into, up to 12
   directives in force in all (the ones under review first, then the others by their review date, soonest first),
   in the same fields: for the global and agent directives, the other global and agent directives; for a project's
   call, **the project's own directives and also every global and every agent directive**, whichever project they
   are for, because a project's directive may merge into one of those. There is one call for the global and agent
   directives, and one call for each ticked project's own directives, even a project with no learning to
   send. A directive is due when its review date has passed or is within 14 days, and one whose text, or whose
   neighbours' text, has not changed since its last suggestion is not sent again. A directive that looks as if it holds a
   secret is held back like a learning. It never sends the provider key. A learning that looks as if it
   holds a secret is held back (M6.8 item 5), but that check misses secrets with no fixed shape. A project for work
   needs your employer's approval first, or a local model through an `openai-compatible` address.

**OpenCode Go.** OpenCode Go (opencode.ai) is an OpenAI-compatible service, so the AI review can use it. Steps 1 to 6
above apply; these are the values. (Tested with OpenCode Go in January 2027; its terms, limits and prices are yours
to check with OpenCode.)

- **Provider type:** `openai-compatible`.
- **Base URL:** `https://opencode.ai/inference/go/openai/v1`. (`https://opencode.ai/inference/go/v1` also routes.)
- **Model:** the model id shown on the API tab of the OpenCode Console, for example `deepseek-v4.1-flash`.
- **Provider key:** the key from the OpenCode Console, stored in step 3. It is sent as `Authorization: Bearer <key>`.
- **OpenCode session header:** turn this setting **on** and save. OpenCode Go refuses a call with no
  `x-opencode-session` header (HTTP 400, `MissingSessionID`), and **Test connection** then says "a required header is
  missing". With the setting on, every call of a run, and the test, sends `x-opencode-session: cairnbook-<16 random hex
  characters>`: a new random id for each run and for each test, the same for every call inside one. It holds no host,
  user or project name and no key material. Saving this setting does **not** remove the stored key (only a changed base
  URL does). Every provider call, for either provider type, also sends `User-Agent: cairnbook/<version>`.
- **A price** on **/ui/prices** for the model, so the cost limits work; without one only the token limit applies.
- **Schedule outside the double-price hours.** OpenCode Go doubles the price of some models during certain UTC
  weekday hours (for the model above, on Monday to Friday between 01:00 and 04:00 and between 06:00 and 10:00 UTC, at
  the time of writing). Cairnbook does not know this, so choose a schedule that runs outside them, and check OpenCode's
  current list. Because the cost limits use the price you entered, a doubled price can spend the day's limit faster.

Each change is a row in the audit trail: `addon.settings` names the settings changed and never a value (so
the project list and the key are not in it), `addon.key_set` and `addon.key_clear` name the add-on only. **The
admin who opted a project in is the one the audit row of that change names, and the time is the row's time; the
row does not say which project changed.** A record of the accepting admin for each project is not kept in this
version (it needs a migration). **Changing the base URL removes the stored key** in the same save, and writes an
`addon.key_clear` row: the card then shows the key as "not stored" (state `not_set`), and you store the key again for the new host.
Saving the same URL, or any other setting, keeps the key.

**The AI review's run history.** The AI review card has a **Run history** link, to `/ui/admin/ai-review/runs`
(an admin signed in with a password; an API key cannot open it). It lists the add-on's runs, newest first, 20 to a
page, with the start and length of each run, how it ended, and counts: learnings sent (followed by "+ n directives"
when the run also sent directives for review, or by "+ no directive review" when a limit stopped its learning calls), suggestions written (followed by "+ n directive suggestions" for those
written on directives, and by "+ n proposals" when the run also saved proposed directive changes), refused replies
(learning and directive replies together), other failures (including directives a valid reply left out, and suggestions and proposals that could not be
saved), tokens and, for a model with a price, the cost. It shows counts only: no error text, no
learning text and nothing the model wrote. The server keeps the newest 100 runs of the job and those under 90 days
old, so older runs drop off the list. A suggestion written by the review carries an "AI review" label on the
Learnings page and on a learning's page; the suggestion records the model (the column `learning_recommendations.model`, since migration 0020), but the label does not show it. No
migration: a binary swap is enough.

**The AI review also suggests on directives (M6.8 item 7).** Each run reviews the directives in force that are due:
the global and agent directives once for the run, and each ticked project's own directives in a call of their own. It
writes at most 5 such suggestions a run, the most overdue first, and only as suggestions: a suggestion is `reaffirm`,
`retire`, `merge` (into another directive it names) or `reword` (with what is wrong in the reason), and it changes
no directive. The newest suggestion is on the **Directives** page, in the row and in the directive's own view, read
only for every reader and labelled "AI review", with the model it was made with. You reaffirm or retire with the
forms that were already there, and reword by hand. These calls count in the same token limit and cost limits as the
learning calls, and a run with no project ticked still makes no call. **The learning calls come first, for every ticked
project, and the directive calls take what the run's limits have left**, so a directive call never takes tokens or
cost from a learning call. A directive call that does not fit what is left is skipped and does not stop the run; the
run's stored detail counts the skipped calls (`directive_calls_skipped`). A run that a limit already stopped during the
learning calls makes no directive call, and this holds for any learning call of the run, not only the first: a later
project's learning call that does not fit stops the run too, and no directive call follows. The run's detail then
holds `directive_calls_not_reached` as 1 and the history shows "+ no directive review". If directive suggestions never
appear, raise Tokens per run or lower Learnings per run. A directive whose reply the
model got wrong (refused, cut off, or left out) is left out of the next runs for a while, two run intervals after the
first failure and then longer, up to 14 days, as a failing learning is, so the same directives are not sent every
run. A suggestion on the Directives page is no longer shown once you have reaffirmed that directive. The run
history shows the directive figures beside the learning ones. The suggestions need the tables of migration 0020
(`directive_recommendations` and `directive_review_failures`, both empty), which is in the same release.

**The server now runs a job scheduler, with nothing scheduled.** `cairnbook serve` starts one background
scheduler, which wakes every 30 seconds, looks for an active add-on that has a job, and starts it when it is
due. When this was added no add-on had a job; since the AI review's "Review run" job (migration 0019, below), the AI review has one, and it runs only while that add-on is on. An upgrade to this
version also applies **migration 0016** (the `jobs` and `job_runs` tables, empty). **It is one way:** the
previous binary refuses the database, and going back means restoring the backup taken before the upgrade,
which loses what the scheduler recorded after it. When a job exists, the schedule and the lock are in the
database, so a restart does not lose a run, and a job that was due while the server was down
runs once and does not catch up. A run happens at least once, not exactly once: if the server crashes during
a run, or the write that records its end keeps failing (it is tried three times), the run is left marked
running and, after its lock lapses (about 31 minutes), the next claim marks it abandoned and runs the job
again. Two runs never overlap as long as the job stops when its time limit (30 minutes) ends, and the clocks
of the processes that share one database agree to within a minute; there is no heartbeat. While an add-on is
off, its job's due time is moved on to its next scheduled time at each check (one interval from now, or the next
daily time), and a run cancelled by the turn-off is due at the next scheduled time after it ended, so turning
it back on starts the job then, not at once. The schedule is read at each check: when a saved change makes the
next run sooner (every 720 hours to daily 03:00, or to a shorter interval), the next run moves to match within
a check and does not wait for the old due time; a change that makes it later takes effect after the one run
due at the old time. A job that is failing, paused or running is not moved. A job whose saved schedule cannot be
read at a check (a database read error) is not started, claimed or moved at that check, and a job first seen at
such a check gets no row yet: the next check that can read it decides, and a job whose settings stay unreadable
never starts. **That is not silent:** the first time a job's schedule cannot be read, the server log has a
warning ("the schedule of an add-on's job could not be read ... check the add-on's settings"), and no more than
one such warning an hour is logged for an add-on, even when the reads alternate between failing and working;
the first good read after a warning is logged once as information, one such line for each warning. The hour is counted from the last warning and survives a recovery, so a new failure within an hour of the last warning is not logged again: a fresh outage can go unlogged for up to about an hour while the last line in the log still reads "can be read again". The lines name the add-on and never the error's text, which can come from the stored settings. While an add-on is off, a check that cannot read the schedule moves nothing. When the schedule cannot
be read as a run ends, the next run is set from the schedule read as the run began. If the schedule was changed
during that run (24 hours to 720, say), that is the old schedule, so the next run can be sooner or later than the
saved one. An admin's resume of a paused job uses the built-in 24 hours when the schedule cannot be read, which can
be shorter than the saved schedule (one extra call, still capped by the daily cost limit). There are two
exceptions to "turning it back on waits". One is an add-on turned off and on again between two checks (30 seconds
apart) with no run under way: no check sees it off, so a job that is due may start at once. The other is an
add-on whose every check while it was off failed to read the schedule: nothing was moved, so the job starts at the
first check after it is on that can read the schedule, at once if it is still due. A failed run is retried after 1, 2, 4 and 8 minutes (or the wait the job asks
for, up to 24 hours), and the fifth failure in a row pauses the job; a paused job is recorded in the `jobs`
table and is not started again. A stop or restart of the server cancels a run under way and waits up to 10
seconds for it to be recorded.

**A paused job shows on the dashboard, and an admin resumes it (no migration).** When a job is paused, the
dashboard of an admin signed in with a password shows a notice for it: the add-on, the job, how many runs
failed in a row, when it paused, and the stored error text, with a link to the add-on's card on Admin >
Add-ons. Nobody else sees the notice. The card has a **Resume job** button. It clears the pause and the
failure count, and sets the next run to its next scheduled time after the click: one interval (the Run every setting, 24 hours
by default) for an every-hours schedule, so there is time to fix the cause first, or the next daily time, which
can be minutes away, so fix the cause before you resume a daily job. The causes are, for example: a provider key that expired, a setting, a host that was
down. If the cause is not fixed the job fails five more times and pauses again. An API key cannot resume a job,
whatever its scope, and each resume writes an audit event, `addon.job_resume`, that names the add-on and the
job and nothing else. While `CAIRNBOOK_ADDONS=off` is set, nothing can be resumed. The error text of a failed run is stored with
Cairnbook keys, `Bearer` tokens and anything that looks like a provider key or token masked, cut to 500 bytes;
the patterns are a net, so a job must still never put a prompt or a response in its error.

**Old run rows are pruned.** About once an hour the scheduler deletes finished `job_runs` rows that started
more than 90 days ago, or that are not among the newest 100 runs of their job, at most 1000 rows at a time. A
run still marked running is never deleted. The `jobs` rows stay, so a job's last result and error stay on its
row. The limits are fixed in this version; there is no setting for them. Nothing needs doing on upgrade, and
the first prune happens when the server starts.

**The server now keeps a digest of what the AI review was last given, and nothing calls it yet.** An upgrade to
this version also applies **migration 0018** (the `review_inputs` table, empty) when the server starts. **It is
one way:** a v17 binary refuses a v18 database, so back up before you upgrade, and going back means restoring
that backup ([Upgrade](#upgrade)), which loses what was written to the table after it. The table holds
**digests only**: a SHA-256 hash for each learning, the id of the suggestion it belongs to and a time, and no learning,
directive or task text. This build has no provider call and writes no suggestion, so the table stays empty until
the review's later cuts land.

**The AI review can now run, and its first runs are yours to start by switching it on.** An upgrade to this
version applies **migration 0019** (the `review_failures` and `review_spend` tables, empty) when the server
starts. **It is one way:** a v18 binary refuses a v19 database, so back up before you upgrade, and going back
means restoring that backup ([Upgrade](#upgrade)), which loses what was written to those tables after it. The
tables hold counts, times and token and cost totals only, no text. The add-on stays **off** until an admin
switches it on, and it reads and sends only the projects an admin has ticked. With it on, the server makes
one outbound call for each ticked project each time the job runs (every N hours, from its setting), to the
provider and base URL on its card. A run **does not start, and makes no call, when no key is stored**, unless
the base URL is `localhost`, a loopback address or a literal address inside the card's allowed ranges. It
stops before it would pass the tokens-per-run setting, and, for a model with a price on the Prices page, before
it would pass the cost per day or per month; **a model with no price has no cost cap**, only the token limit.
The run writes suggestions only. It never accepts, rejects or retires a learning. "Run now" and "Test
connection" are not built yet.

**`CAIRNBOOK_ADDONS=off` turns every add-on off, for recovery.** Use it when an add-on stops the server from
working and you cannot reach the page to turn it off. Set it in the environment of `cairnbook serve`, for a
systemd unit with `systemctl edit cairnbook`, adding

```ini
[Service]
Environment=CAIRNBOOK_ADDONS=off
```

and then `systemctl restart cairnbook`. While it is set, no add-on runs whatever the page last
said, the page shows every add-on as forced off with its controls disabled, a switch or a
settings change is refused, and the log says so at start. Only the value `off` counts, in any
case (`OFF` and `Off` work) and with spaces around it ignored; any other non-empty value, `0`
and `false` included, is logged and ignored. Nothing is deleted. Remove the lines
(`systemctl edit cairnbook` again, or delete the drop-in file) and restart, and each add-on is
as it was. A row of the `addons` table whose add-on this version does not have (after a
downgrade, say) is kept, listed on the page as unknown, and logged once at start; it never
stops the server. This description is from the code and its tests; the `systemctl edit` steps
were **not tested on a real unit in this build**.

## Provider key

An add-on that calls an outside provider, such as the scheduled AI review, needs the provider's API key. Cairnbook
stores it **encrypted**, and holds the encryption key **outside the database**, so a copy of the database (a
backup, an off-site copy) does not carry the provider key in clear text. **The AI review holds one, entered on
Admin > Add-ons ([Add-ons](#add-ons)); nothing calls a provider with it yet.** What follows is what to prepare
before you enter it, and what to expect. The upgrade that added the storage applied **migration 0017** (the `addon_secrets` table) when the
server started. **It is one way:** the previous binary refuses the database, and going back means restoring the backup taken before the
upgrade ([Upgrade](#upgrade)).

**The encryption key** is 32 random bytes written as 64 hex characters in a file. Make it once, on the server,
readable only by the service user:

```bash
sudo install -d -m 0700 -o cairnbook -g cairnbook /etc/cairnbook
openssl rand -hex 32 | sudo -u cairnbook tee /etc/cairnbook/secret-key > /dev/null
sudo chmod 0600 /etc/cairnbook/secret-key
ls -l /etc/cairnbook/secret-key
```

The last line must show `-rw-------` and the owner `cairnbook`. The folder is mode 0700 and owned by the service
user, so the file is not open to others in the moment between the second and the third command.

**Tell the server where it is,** one of two ways:

1. A flag. Add `--secret-key-file /etc/cairnbook/secret-key` to the `ExecStart` line of a drop-in
   (`systemctl edit cairnbook`; the drop-in must clear `ExecStart=` and repeat the whole line, as the
   [unit](#the-systemd-unit) shows it).
2. A systemd credential, with no flag. Add this drop-in, and the server finds the file named
   `cairnbook-secret-key` in `$CREDENTIALS_DIRECTORY`, which systemd sets for the unit:

   ```ini
   [Service]
   LoadCredential=cairnbook-secret-key:/etc/cairnbook/secret-key
   ```

   systemd reads the source file as root and gives the service its own copy in `$CREDENTIALS_DIRECTORY`, in a
   directory only the unit can reach. Per systemd's source (`src/core/exec-credential.c`, `write_credential`),
   the copy is set to mode 0400 first, and then the unit's user is given read access through an ACL; only on a
   file system with no ACLs does systemd chown the copy to that user instead, and that copy stays 0400. So only
   a **root-owned** copy with an ACL shows group bits: `ls -l` and `stat` show the ACL **mask** in the group
   bits, so the copy looks like **mode 0440**, but that is 0400 plus an ACL for the service user: the owning
   group has no access and no group member can read it. **This version accepts that mode for the credential**
   (group read only, and only on a file root owns; group write, group execute and any bit for others are still
   refused, and so is group read on a file that anyone else owns). The looser rule applies to anything started
   with `CREDENTIALS_DIRECTORY` set, not only to systemd. Two limits remain: the server does not look up the
   ACL, so a root-owned file that really is group-readable, with no ACL, is still accepted; and when the server
   runs as root the owner check adds nothing. **Versions before this one refuse the 0440 copy** and the unit
   goes into a restart loop, so on an older version use the flag (way 1) instead. The flag's file keeps the
   strict rule below.
   `LoadCredentialEncrypted=` works too, with a file made by `systemd-creds encrypt`; such a file is tied to the
   host, so on a new host it is made again from the key you kept (below).

Then `systemctl restart cairnbook`. With neither, no provider key can be stored, and the server says nothing
about that: it is the state of a server that does not use an add-on with a key. (If the database already holds a
provider key, the server does log one warning at start for each such add-on, whatever the configuration; see
"After a restore" below.) If both are given, the flag wins.

**The server refuses to start** when the key file can be read or written by group or others (any of the mode bits
`0077`), when it is not a regular file, or when it does not hold a key (it must be exactly 64 hex characters, with a
newline allowed). For a **systemd credential** the mode rule is narrower: group read is allowed, on a file root
owns, and the server refuses when group can write or execute it or others have any access to it (the bits `0037`),
and when group can read it and root does not own it. The message names the problem and the fix and never prints the path or what the file holds.
Fix the mode (`chmod 0600`) and start again. A file that is **named and does not exist** does not stop the
server: it starts, logs one warning, and any add-on that holds a provider key stays off (below). The check
reads the mode from the open file. It is skipped on Windows, which has no such bits.

**Back the key file up, and keep it apart from the database copies.** The database copies (the folder `backup`
writes to, the off-site copy) must not hold the key file, and the key file must not be in the same bucket or
folder as them: someone who holds both can read the provider key. Keep a copy somewhere else you control, such
as a password manager or an offline medium, and put it back with `chmod 0600` and the service user as its
owner. **If you lose it, the stored provider key cannot be read by anyone, you included.** Nothing else is lost:
the add-on is held off, and you set the provider key again with a new encryption key.

**After a restore without the encryption key** the server starts and nothing crashes. A provider key it cannot
open is reported as **needs the key again**, and its add-on is **not active**: its job does not start and it
makes no call, whatever its switch says. At start the server logs one warning for each such add-on, naming the
add-on and never a path or any key text, also when no encryption key is configured at all. The switch is kept, so putting the old key file back and restarting
brings the add-on back as it was, and so does setting the provider key again. (Admin > Add-ons shows this state as
`needs_key`, and the add-on as "on, not active: needs key".) To change the encryption key on purpose: write a new file, restart, and set the
provider key again; the old stored value cannot be opened by the new key, and meanwhile the add-on is off.

**What it protects, and what not.** It protects a copy of the database taken without the key file. It does not
protect against a person who can read both on the running server (root, or the service user), or the memory of
the running process. The provider key is write-only: after it is set, Cairnbook shows only that it is set and its
last four characters (for a key of 16 characters or more; a shorter one shows none). Those four characters are
stored in clear beside the encrypted value, so that they can be shown also when the value cannot be opened.
Nothing logs the key, and every change is an audit row (`addon.key_set`, `addon.key_clear`) that names the add-on
and holds no part of the key.

**Not built here:** supplying the key by environment or file only, so that nothing is stored. These steps are from the code and its
tests; the file commands and the drop-ins were **not tested on a real unit in this build**.

## Restore

`cairnbook restore` replaces the database. It is confirmed at a terminal, by typing the
database path, and it never deletes anything: the old database is moved aside.

1. Stop the server. The restore checks a readable database for a running server. For
   a file it cannot read as SQLite, it probes the file's lock bytes. That refuses when
   it finds a lock, but it cannot see every holder, and on some systems it cannot check
   at all ([DESIGN.md §5.2.1](DESIGN.md#521-backup-and-restore-m2-74)). So stop the
   server yourself first:

   ```bash
   systemctl stop cairnbook
   ```

2. Run the restore from an interactive shell as the service user:

   ```bash
   sudo -u cairnbook /usr/local/bin/cairnbook restore --db /var/lib/cairnbook/cairnbook.db /var/backups/cairnbook/cairnbook-20261031T023000Z.db
   ```

3. Start the server again, and check the log:

   ```bash
   systemctl start cairnbook
   journalctl -u cairnbook -n 20
   ```

A restore into a path with no database refuses when a `-wal` or `-shm` file is beside that
path. It names the files and changes nothing: SQLite would replay a `-wal` it finds beside a
database it opens. Check those files, move them out of the folder yourself, and run the
restore again.

The old database stays at `/var/lib/cairnbook/cairnbook.db.pre-restore-<UTC time>`. Keep it
until the restored server checks out, then delete it yourself.

**If a restore fails.** A restore that stops after its first move says where the
database before it is, and the commands that put it back. In short: stop `cairnbook`, move
any file now at `/var/lib/cairnbook/cairnbook.db` aside, then run the `mv` command the error
printed. The server also refuses to create an empty database over an interrupted
restore, and names the file. The full steps are in the README under "If a restore
fails".

## Off-site copy

The backups in `/var/backups/cairnbook` sit on the same machine as the database. A lost disk, a
deleted server or a break-in takes both. Send a copy somewhere else, **encrypted before it
leaves the server**, so the place that holds it never sees your data. The data holds your
projects' decisions and lessons, and the database also holds user accounts and key hashes. This
section uses [`age`](https://age-encryption.org) to encrypt and [`rclone`](https://rclone.org)
to send. Any other tool that does the same two jobs will do; `cairnbook` itself neither
encrypts nor sends anything. The commands below are the tools' documented forms. They were not
run for this page: the `cairnbook` commands in [Restore drill](#restore-drill) were.

### Make the key pair, on your own machine

`age` encrypts to a public key, so the server holds only the half that locks. The half that
unlocks stays off the server. Make the pair on your own machine, not on the server:

```bash
age-keygen -o cairnbook-offsite.key
```

It prints `Public key: age1...` and writes the private key to the file. Put the file in a
password manager or on an offline disk, and copy it to **more than one place you control**: a
copy you cannot decrypt is no copy. Only the `age1...` public key goes on the server. **Never
put the private key on the server**, in a repository, a ticket or a chat. Lose it and every
off-site copy is unreadable; leak it and every off-site copy is readable by whoever holds the
copies.

### The job

Make the staging folder, owned by the service user and private, next to the backup folder and
not inside it. `backup prune` leaves other names alone, but nothing else should share its
folder:

```bash
install -d -m 0700 -o cairnbook -g cairnbook /var/backups/cairnbook-offsite
```

Configure the remote once, as the service user, with a config file only that user reads. The
rest of this page names the remote `offsite`; any destination `rclone` supports works (an
object store, an SFTP host, another cloud drive):

```bash
install -d -m 0700 -o cairnbook -g cairnbook /etc/cairnbook-offsite
sudo -u cairnbook RCLONE_CONFIG=/etc/cairnbook-offsite/rclone.conf rclone config
```

**The server holds these credentials, so a break-in can use them.** The config file belongs to
the same user that runs `serve`, and `ProtectSystem=strict` in the unit makes `/etc` read-only,
not hidden. Anyone who takes over the server can read the file and, with credentials that may
delete or overwrite, can delete or overwrite the off-site copies too. So the off-site copy
survives a break-in only if what the server's key can do is limited at the provider, and
**"cannot delete" is not enough on its own**. What works depends on the backend (none of
this was run here; check each against your provider's documentation):

- **S3 and S3-compatible stores.** A key with `PutObject` and without `DeleteObject` can still
  **overwrite** an existing object: no permission means "create but not replace", and rclone
  sends no conditional write by default. Such a key protects the copies only together with
  **versioning** (an overwrite then keeps the old version) with `DeleteObjectVersion` denied
  to the key, or with **object lock**. The key must also be denied every right to change the
  bucket's protection: `PutBucketVersioning` (versioning), `PutBucketObjectLockConfiguration`
  and `PutObjectRetention` (object lock settings and retention), `PutObjectLegalHold` (legal
  holds), `BypassGovernanceRetention` (governance bypass), `PutLifecycleConfiguration`
  (lifecycle rules), and `PutBucketPolicy` and `DeleteBucketPolicy` (the bucket policy). A stolen key that can change these can turn
  the protection off, then overwrite or delete.
- **Backblaze B2.** B2 keeps every version of a file, so a key without the `deleteFiles`
  capability behaves as add-only: an overwrite or a delete leaves the earlier versions. Give
  the key none of `writeBuckets` (bucket settings), `writeBucketRetentions`,
  `writeFileRetentions` and `writeFileLegalHolds` (object lock and legal holds), or
  `bypassGovernance`, for the same reason.
- **Other backends** (an SFTP host, a cloud drive): look for a version history or a
  write-once mode the account can be limited to. With none, treat the copy as not surviving a
  break-in.

The key also needs the rights rclone itself uses, or the job fails or, worse, loses a check:
**list** (the job's `lsf` check for a copy already sent, and your weekly look), **put**, the
right to **read back** what it wrote (rclone checks every upload with a HEAD, which needs
`GetObject` on S3), and `CreateBucket` unless the remote sets `no_check_bucket = true` in its
config (set it when the bucket exists). Without the list right the job stops on its first
listing; without `CreateBucket` and without `no_check_bucket` every send fails.

If the credentials cannot be limited, the off-site copy protects against losing the disk, not
against whoever gets onto the server. Deletes need a second credential that is never on the
server: see [How long the off-site side keeps copies](#how-long-the-off-site-side-keeps-copies).

Also hide the folders from the service itself, so that a break-in through `serve` cannot read
the config. The job runs from cron, outside the unit, so it still can. The `-` makes systemd
ignore a path that is not there. Add a drop-in with `sudo systemctl edit cairnbook`:

```ini
[Service]
InaccessiblePaths=-/etc/cairnbook-offsite -/var/backups/cairnbook-offsite
```

Then `sudo systemctl restart cairnbook`. This does not stop someone who already has a shell as
`cairnbook`; the add-only credentials are what limit that. The drop-in was not tested here.

`/usr/local/bin/cairnbook-offsite`, mode 0755, owned by root (the service user runs it and must
not be able to edit it). Put your own `age1...` public key in `RECIPIENT`. Cron starts jobs with
a short `PATH` (`/usr/bin:/bin`), so the script sets its own, and it logs its result to the
system log, since a job that runs from cron has nobody to read its output:

```sh
#!/bin/sh
# Encrypt the newest cairnbook backup and send it off-site. Stops at the first failure.
set -eu
umask 077
PATH=/usr/local/bin:/usr/bin:/bin
SRC=/var/backups/cairnbook
STAGE=/var/backups/cairnbook-offsite
RECIPIENT=age1...your-public-key...
REMOTE=offsite:cairnbook
PING_URL=   # optional: a monitor's push URL, called after a good run (see below)
export RCLONE_CONFIG=/etc/cairnbook-offsite/rclone.conf

name=
# Remove the staged file on every exit, and log how the run ended.
trap 'rc=$?; rm -f "$STAGE/$name.age"; if [ "$rc" -eq 0 ]; then logger -t cairnbook-offsite "sent $name"; else logger -t cairnbook-offsite "FAILED (exit $rc) $name"; fi' EXIT

# Refuse to send a newest copy that fails its integrity check. A dry run of prune checks it
# and exits 1 if it fails; it deletes nothing.
/usr/local/bin/cairnbook backup prune "$SRC" >/dev/null

# The stamps in the names sort in time order, so the last match is the newest copy. A name
# that does not match the stamp form is not a copy the prune or this job looks at.
newest=
for f in "$SRC"/cairnbook-????????T??????Z.db; do newest=$f; done
if [ ! -f "$newest" ] || [ -L "$newest" ]; then echo "no backup copy in $SRC" >&2; exit 1; fi
name=$(basename "$newest")

# A copy made on the first of the month (by its stamp, not by today's date) also goes to a
# folder that is kept longer. The day is characters 7 and 8 of the stamp.
stamp=${name#cairnbook-}
rest=${stamp#??????}
day=${rest%%T*}

# What each target folder already holds. These are plain assignments, so a failed listing
# (network, credentials, no list right) stops the job under set -e; it is never read as "no".
# Make both folders once by hand first (see below), since some remotes fail on a missing one.
in_daily=$(rclone lsf "$REMOTE/daily" --include "$name.age")
want_monthly=no
in_monthly=
if [ "$day" = "01" ]; then
    want_monthly=yes
    in_monthly=$(rclone lsf "$REMOTE/monthly" --include "$name.age")
fi

# Everything this copy needs is already there: the night's backup did not run. Say so, and do
# not overwrite the remote copy. A run that sent the daily copy and failed on the monthly one
# gets past this check, and sends only what is missing.
if [ -n "$in_daily" ] && { [ "$want_monthly" = no ] || [ -n "$in_monthly" ]; }; then
    echo "$name is already off-site: no new backup since the last send" >&2
    exit 1
fi

age -r "$RECIPIENT" -o "$STAGE/$name.age" "$newest"
[ -s "$STAGE/$name.age" ]
[ -n "$in_daily" ] || rclone copyto "$STAGE/$name.age" "$REMOTE/daily/$name.age"
if [ "$want_monthly" = yes ] && [ -z "$in_monthly" ]; then
    rclone copyto "$STAGE/$name.age" "$REMOTE/monthly/$name.age"
fi
# A monitor that cannot be reached does not fail a copy that was sent.
[ -z "$PING_URL" ] || curl -fsS -m 10 -o /dev/null "$PING_URL" || true
```

Run it by hand once, as the service user, before you schedule it, and look at the remote. `sudo`
has its own `PATH`, so a pass here does not show that cron finds the tools; the script's `PATH`
line does that, and the log line (`journalctl -t cairnbook-offsite`, or `/var/log/syslog`) shows
the run:

```bash
sudo -u cairnbook RCLONE_CONFIG=/etc/cairnbook-offsite/rclone.conf rclone mkdir offsite:cairnbook/daily
sudo -u cairnbook RCLONE_CONFIG=/etc/cairnbook-offsite/rclone.conf rclone mkdir offsite:cairnbook/monthly
sudo -u cairnbook /usr/local/bin/cairnbook-offsite
sudo -u cairnbook RCLONE_CONFIG=/etc/cairnbook-offsite/rclone.conf rclone lsl offsite:cairnbook/daily
```

Then add the schedule to `/etc/cron.d/cairnbook-backup`, after the 02:45 prune, so that the
backup it sends is the night's. In a file under `/etc/cron.d`, `MAILTO` is set in the file, and
cron mails **any** output a job makes, not only failures. The mail goes nowhere on a host with
no mail system, so also use the log line, or a monitor that is called on success:

```cron
MAILTO=you@example.com
15 3 * * * cairnbook /usr/local/bin/cairnbook-offsite
```

(`MAILTO` applies to every line of the file, the backup and prune lines too. If the file
already sets it, keep one.) A job that never starts logs nothing, so set `PING_URL` to a push
URL of a monitor such as Uptime Kuma, which alerts when the call does not arrive. The script
makes no output on success.

### How long the off-site side keeps copies

**`cairnbook backup prune` does not reach the off-site side**: it deletes in one local folder
only. Nothing deletes remote copies unless you set it up. A simple rule: keep the daily copies
for 35 days and the first-of-the-month copies for 400 days (about 13 months). Read the dry run
first, then delete:

```bash
rclone delete --dry-run --min-age 35d offsite:cairnbook/daily
rclone delete --dry-run --min-age 400d offsite:cairnbook/monthly
```

Run the same lines without `--dry-run` from your own machine, once a month, with a second
credential that can delete and is **never on the server**. They are not in the server's job on
purpose: the server's credentials are add-only (see above), so they could not run them, and
credentials that could would be what a break-in uses to destroy the copies. On a remote with
versioning, `rclone delete` only hides the current version; the earlier versions stay and still
count as copies. Delete them with the provider's lifecycle rule, or with a command for
non-current versions (`rclone backend help offsite:` lists what the backend offers). On a
remote with object lock a copy cannot be deleted until its lock period ends, so choose a lock
period no longer than the retention above, and see
[Old backups and redaction](#old-backups-and-redaction) for what that means for a redact.
None of this was run here.

### Check that it works

- **Every week, look at the size and the age.** The newest remote copy should be from last
  night, and a little larger than the backup it came from (`age` adds a header of a few hundred
  bytes, and 16 bytes for every 64 KiB). Compare it with the newest local copy, on the server,
  as the service user (the config is readable by that user only):

  ```bash
  sudo -u cairnbook ls -l /var/backups/cairnbook
  sudo -u cairnbook RCLONE_CONFIG=/etc/cairnbook-offsite/rclone.conf rclone lsl offsite:cairnbook/daily
  ```

  A remote copy that is empty, much smaller than the local one, or older than a day is a
  failed job. So is a `FAILED` line from `journalctl -t cairnbook-offsite`.
- **Every month, decrypt one.** The size check does not show that the copy decrypts. The
  [restore drill](#restore-drill) does, and is the check that counts.

## Restore drill

A backup you have not restored is not yet a backup. Run this drill **once a month**, and after
any change to the backup job, the off-site job or the key. It is also the M8 exit check,
"backups verified by a restore to a scratch server". Allow half an hour. Do not copy the
encryption key file ([Provider key](#provider-key)) to the scratch machine: once a provider key is
stored, the scratch server logs the `needs_key` warning, and that is the sign the key stayed apart
from the copy.

Run it on a **scratch machine, never the live server**: your own machine, or a throwaway
one, with the `cairnbook` binary of the same version as the server, or newer. A restore
refuses a backup whose schema is newer than the binary, and migrates an older one to the
binary's schema. The scratch machine needs `age` and `rclone` (read access to the remote is
enough) and, for a moment, the private key from your password manager.

1. **Fetch the newest copy.** Make a folder only you can read, and fetch into it:

   ```bash
   mkdir -m 0700 drill && cd drill
   rclone lsf offsite:cairnbook/daily | sort | tail -n 1
   rclone copyto offsite:cairnbook/daily/cairnbook-20261031T023000Z.db.age cairnbook-20261031T023000Z.db.age
   ```

   Use the name the second line printed. Note the time: you compare with the live server at
   about this time in step 4.

2. **Decrypt it.** `age` asks for nothing but the key file:

   ```bash
   age -d -i /path/to/cairnbook-offsite.key -o cairnbook-20261031T023000Z.db cairnbook-20261031T023000Z.db.age
   ```

   A wrong key, or a file that was changed after it was encrypted, fails here. That is the
   failure you are looking for. It may leave a partial output file: delete it, and do not
   restore from it.

3. **Restore it to a scratch path.** Run it from an interactive shell: it refuses when stdin is
   not a terminal, and asks you to type the path. With no database at the path, it creates one:

   ```bash
   cairnbook restore --db ./scratch.db ./cairnbook-20261031T023000Z.db
   ```

   You should see, with your paths and schema version:

   ```
   backup ./cairnbook-20261031T023000Z.db: verified (integrity ok, schema version 12)
   No database is at ./scratch.db now. This creates it from the backup ./cairnbook-20261031T023000Z.db.
   To confirm, type the database path exactly as given: ./scratch.db
   no database was at ./scratch.db: nothing was moved
   restored ./scratch.db from ./cairnbook-20261031T023000Z.db; the schema is at version 12
   ```

   The line with `integrity ok` is the check that the copy is a whole database.

4. **Compare it with the live server.** Run `db status` on the scratch copy, and on the live
   server at about the same time (as the service user, [above](#looking-at-the-database)):

   ```bash
   cairnbook db status --db ./scratch.db
   sudo -u cairnbook /usr/local/bin/cairnbook db status --db /var/lib/cairnbook/cairnbook.db
   ```

   The schema versions match, if the binaries do. For the tables the server only adds to
   (`tasks`, `events`, `learnings`, `directives`, `notes`, `api_keys`, `users` and
   `account_events`), the copy's count is **at or just below** the live one: the copy is from
   the night before, so it lacks what was written since. A count above the live one, or one of
   those tables empty on the copy and not on the live server, is a finding. Some tables lose
   rows in normal use and can differ either way: `ui_sessions` (sign-out and expiry delete
   rows), `steps` (pending steps are deleted) and `task_criteria`, `task_files`,
   `task_lessons` and `task_mistakes` (a re-close rewrites them). A difference there is not a
   finding by itself.

5. **Start a server on it, and check it answers.** The scratch server uses flags only; there is
   no config file. Bind it to the loopback address, on a port nothing uses:

   ```bash
   cairnbook serve --addr 127.0.0.1:18080 --db ./scratch.db
   ```

   In a second terminal:

   ```bash
   curl -q -s http://127.0.0.1:18080/healthz
   ```

   You should see `{"status":"ok"}`, and the server's `listening` log line says `active_keys=`
   with the number of keys the copy carries. `/healthz` does not touch the database, so the log line
   and a sign-in at `http://127.0.0.1:18080/ui/` are the proof that the data is readable.

   **The copy carries the live accounts.** It holds every user (with the hash of the password)
   and every key (as its hash) that existed when the backup was made, and the web sessions that
   were open. So the scratch server accepts the same passwords and keys as the real one. Never
   bind it to anything but `127.0.0.1`, never put it behind a proxy or a tunnel, and do not run
   it on a machine other people can reach. Stop it with Ctrl-C when you are done.

6. **Remove the scratch copy and the key.** Delete the whole drill folder, so no copy of your
   data or the private key stays on the scratch machine:

   ```bash
   cd .. && rm -r drill
   ```

   Remove the private key file from the scratch machine too, if you copied it there.

7. **Record the date.** Write down the date, the name of the copy, the row counts you compared
   and whether anything was wrong, in the place you keep your operations notes. The next drill
   is due a month on. A drill that was not recorded did not happen.

A step that fails is a finding, not a retry: the off-site copy cannot be relied on until it is
fixed. Take a new backup, send it, and run the drill again.

## Old backups and redaction

The redact action (M6.7 item 3) replaces leaked text in the live database. **It does not reach
a backup made before it.** And a backup made right after it is not clean for that reason
alone. The application stops returning the text at once, but the old text can stay in the
file: in the search index's shadow tables, in the write-ahead log and in free space
([DESIGN.md §10.2](DESIGN.md#102-redaction-and-project-archive-m67), "Old text left in the
file"). `cairnbook backup` is `VACUUM INTO`, which copies the shadow tables as they are. So
which backups are clean depends on what the server did to its file after the redact:

- **A server without the file cleanup of M6.7 item 3** (it turns on secure-delete for the
  search index and for the core file, and checkpoints the log after a redact): **a backup taken
  after a redact may still hold the text.** Do not retire any older copy on the strength of a
  newer one.
- **A server with it:** a backup taken after the redact has finished is the clean copy that
  item 3's test describes (the text absent from the raw bytes of the database, its log and a
  backup made afterwards). The cleanup came in migration 0013, so a server has it when
  `cairnbook db status` prints a schema version of 13 or later. A version below 13 means it has
  not: upgrade first. The check you run is the byte check below. The live `.db` of a database
  that was in use before the upgrade can still hold the text until the one-time
  [compaction](#compacting-a-database-that-was-in-use-before-the-upgrade) has run, so the byte
  check on the live file may find it until then; that does not make a backup made after the
  redact on a server with the cleanup unclean, since `backup` copies no free pages.

Every copy of the database from before the redact holds the text, and so may every copy made
after it on a server without the cleanup:

- every `cairnbook-*.db` in `/var/backups/cairnbook`;
- every `pre-upgrade-*.db` in `/var/backups/cairnbook`, which `backup prune` never deletes;
- every `cairnbook.db.pre-restore-*` file a restore left, in `/var/lib/cairnbook` beside the live
  database (not in the backup folder);
- the `compact-<stamp>.db` in `/var/backups/cairnbook` that the
  [compaction](#compacting-a-database-that-was-in-use-before-the-upgrade)
  writes, a full copy made before the first redact;
- a partial copy in a `.cairnbook-backup-*` folder that a killed backup left beside the
  output (see [Backup](#backup));
- every file a `cairnbook export` made that you kept;
- every off-site copy, in `daily/` and in `monthly/`, and any `.age` file in
  `/var/backups/cairnbook-offsite`, where a failed off-site run can leave one (the script
  above removes it on exit, but a run killed outright cannot);
- any copy a restore drill left on another machine;
- a scratch copy made for a check (such as the M6.7 exit-check runs), on the scratch machine or,
  if it was not removed at once, in a `scratch-*` folder in `/var/backups/cairnbook`. Make such
  a copy as the service user into a 0700 folder, and bring it to the scratch machine with one
  transfer that stages no readable copy, from the scratch machine, into a 0700 folder there
  (as in "Restore drill", step 1: `mkdir -m 0700 drill && cd drill`, and keep every later
  file, the restore and the `-wal` and `-shm` included, inside `drill`):
  `ssh <live host> sudo -u cairnbook cat <the copy> > scratch-copy.db`. A non-zero exit from
  `ssh` means the file is partial: delete it and run the stream again. The login needs
  passwordless sudo, since ssh has no terminal for a prompt (`ssh -t` would mix the prompt into
  the stream and turn line endings into CRLF, which breaks a binary file). A login that has
  it already needs nothing more. A sudoers rule made only for this, such as `cat` under the
  backups folder with a wildcard, lets that login read anything the `cairnbook` user can,
  the live database included, because the wildcard matches `/` and `..`: add it only for the
  check and remove it right after. Make no intermediate copy on the live host, such as a
  `sudo cp` into a home folder or `/tmp`: it would be another copy of the live accounts. Then
  remove the folder on the live server straight away: a scratch copy must not stay on the live
  host. Fetching the newest live backup for a check is a copy, never a move: the original stays
  in `/var/backups/cairnbook`, and its stream goes into `drill` too, to a file named for the copy:
  `ssh <live host> sudo -u cairnbook cat /var/backups/cairnbook/cairnbook-<stamp>.db > cairnbook-<stamp>.db`.
  The restore then reads it from `drill`: `cairnbook restore --db ./restore-check.db ./cairnbook-<stamp>.db`.

### The byte check

A check that the text is absent from a file, without putting the text on a command line (it
would land in the shell history and the process list). Run it as root, from a folder only root
can read (the backup folder is 0700 and owned by `cairnbook`, so root or that user reads it),
and remove the folder afterwards:

```bash
install -d -m 0700 secretcheck
# Put the text in secretcheck/secret.txt with an editor, one line per piece, no blank lines:
# a blank line matches every line of every file.
LC_ALL=C grep -c -F -f secretcheck/secret.txt /var/backups/cairnbook/cairnbook-<stamp>.db
```

`0` means the text was not found in that file; any other number means it was. Run it on the
new backup, and, if you want to know about the live file, on the database and its `-wal`.
Decrypt an off-site copy into the same folder first. What this proves: the bytes of that file
hold no run of bytes that equals the text, as you typed it. What it does not:

- **It does not see what the search index holds.** FTS5 stores terms one at a time, after the
  tokenizer has folded them, and compresses neighbouring terms inside a page. The text in
  `search_index_data` almost never appears as the run of bytes you typed, so a `0` says nothing
  about the index, which is the place DESIGN §10.2 names. The check covers the text in the
  tables, the log and free space. For the index, the only evidence is that the server has the
  file cleanup (schema version 13 or later): the byte check cannot show it.
- It is a byte search, so it does not see a copy that is compressed or encrypted, text in
  another case or encoding, or text split by a page boundary.

A `0` is evidence, not proof, and it never replaces the first gate below (a server with the
file cleanup). When you are done:

```bash
rm -r secretcheck
```

### Retiring the old copies

Do this only when the redact has finished, the server is one with the file cleanup, and the
byte check is `0` on the new backup. Until then, **delete nothing**.

1. **Take a new backup after the redact**, as the service user, under the same name form the
   cron line uses. The name matters: the prune and the off-site job only treat a file named
   `cairnbook-<UTC stamp>.db` as a copy, so a backup under another name is never the newest.

   ```bash
   sudo -u cairnbook /usr/local/bin/cairnbook backup --db /var/lib/cairnbook/cairnbook.db "/var/backups/cairnbook/cairnbook-$(date -u +%Y%m%dT%H%M%SZ).db"
   ```

2. **Run the byte check on it.** If it finds the text, stop, delete that backup, and do not
   send it off-site: the cleanup is not in effect, and the earlier copies are not worse than
   it. If it was already sent, delete the off-site copy too.
3. **Send it off-site**: run the job, which sends the newest copy:

   ```bash
   sudo -u cairnbook /usr/local/bin/cairnbook-offsite
   ```

4. **Run the [restore drill](#restore-drill) on that new off-site copy**, with the key you
   hold: fetch it, decrypt it, restore it, and run the byte check on the decrypted file. Do
   not go on until it passes. Step 6 leaves this as the only off-site copy, and nothing
   else has shown that it decrypts (a changed `RECIPIENT` or a lost key file would only show
   at the next drill).
5. **Delete the local copies from before the redact**, by hand and only after step 4's
   restore drill of the new off-site copy has passed. Delete only the files you can name from
   before the redact, by folder:
   - in `/var/backups/cairnbook`: the `cairnbook-<stamp>.db` backups with a stamp earlier than the
     new one, the `pre-upgrade-*.db` and `compact-*.db` files, any `scratch-*` folder, and any
     `.cairnbook-backup-*` folder;
   - in `/var/lib/cairnbook`, beside the live database: the `cairnbook.db.pre-restore-*` files
     (and any `-shm` a restore moved beside one);
   - in `/var/backups/cairnbook-offsite`: any `.age` file;
   - wherever you kept it: any export.

   List them first and
   read the list. Run no `backup prune` for this: it picks copies by name but keeps the newest
   copy of each of the latest days, weeks and months, and does not know which copies came
   before the redact, so a narrow policy can delete a good copy made after it.
6. **Delete the off-site copies from before the redact**, from your own machine, with the
   delete-capable credential. This may run days after step 3, and the nightly job will have
   sent clean copies since, and a first-of-the-month copy may have gone to `monthly/`. So
   delete only the names whose stamp is **earlier than the new copy's**, and keep the rest.
   Write each list, read it, then delete from it (the names compare as text, and the stamps
   sort in time order):

   ```bash
   rclone lsf offsite:cairnbook/daily | awk '$0 < "cairnbook-<new stamp>.db.age"' > old-daily.txt
   rclone lsf offsite:cairnbook/monthly | awk '$0 < "cairnbook-<new stamp>.db.age"' > old-monthly.txt
   cat old-daily.txt old-monthly.txt
   rclone delete --dry-run --files-from old-daily.txt offsite:cairnbook/daily
   rclone delete --dry-run --files-from old-monthly.txt offsite:cairnbook/monthly
   ```

   Then run the last two lines without `--dry-run`. A monthly copy from before the redact is
   deleted with the rest, so there may be no monthly copy until the next first of the month.
   On a remote with versioning, the earlier versions stay behind a delete: remove them with the
   provider's rule or the backend's non-current-version command, and check with a listing of
   versions (for S3, `rclone ls --s3-versions`). On a remote with object lock the copies stay
   until their lock period ends, whatever you delete; the text stays readable by whoever holds
   the key until then. Write the lock's end date in your notes.

If you keep an older copy, for example because it is the only good copy before a corruption,
keep it encrypted and say so in your notes: it still holds the text, and a restore of it
brings the text back. Encryption protects the file from outsiders; it does not remove the
text from it, and anyone with the private key can read it.

## Upgrade

Upgrade the server before its clients ([DESIGN.md §5.4](DESIGN.md#54-the-http-wire-form)).
Migrations are one-way: a new binary changes the schema when it starts, and an old binary
cannot read it back. So keep the old binary, and take the backup after the server has
stopped and before the new binary starts, so that no write is missed. Both are needed to
go back. The block below is the same as the one [the wiki's Upgrade page](https://github.com/djm56/cairnbook/wiki/Upgrade)
gives; change both together. It stops first, then backs up, and the backup must exist before anything is installed.

```bash
STAMP=$(date -u +%Y%m%dT%H%M%SZ)
/usr/local/bin/cairnbook version && \
install -d -m 0700 -o cairnbook -g cairnbook /var/backups/cairnbook && \
systemctl stop cairnbook && \
cp -p /usr/local/bin/cairnbook /usr/local/bin/cairnbook.prev-$STAMP && \
sudo -u cairnbook /usr/local/bin/cairnbook backup --db /var/lib/cairnbook/cairnbook.db /var/backups/cairnbook/pre-upgrade-$STAMP.db && \
ls -l /var/backups/cairnbook/pre-upgrade-$STAMP.db && \
install -m 0755 /home/you/cairnbook-linux /usr/local/bin/cairnbook && \
systemctl start cairnbook
/usr/local/bin/cairnbook version
journalctl -u cairnbook -n 20
curl -sS https://<host>:8788/healthz
```

The lines before `systemctl start cairnbook` are joined with `&&`. Each runs only when the one
before it succeeded. If one prints an error, stop there. Nothing after it has run, and the
old binary is still installed. If the server was already stopped, `systemctl start cairnbook`
starts the old build again, on a database that no migration has changed. The new binary is
`/home/you/cairnbook-linux` after `make push`, which copies it to the home directory of the SSH
user. On a server you built on the server, it is `bin/cairnbook` in the checkout. Use the file
you copied. The `ls -l` line is the gate: do not install until it lists the backup. Fill in
`<host>`. The block runs as root, as the wiki's does, so its lines run without `sudo` except
the `backup` line, which runs as `cairnbook`. The stamp is set on the first line, so run the
whole upgrade in the same shell.

Migrations run when the server starts, so the first start after an upgrade may change the
schema. Keep `cairnbook.prev-<UTC time>` and the pre-upgrade backup until the new server has run
cleanly.

**Roll back.** Restoring the old binary alone is not enough: the old binary does not
understand the new schema. Put back the old binary **and** the pre-upgrade backup:

```bash
systemctl stop cairnbook
install -m 0755 /usr/local/bin/cairnbook.prev-<UTC time> /usr/local/bin/cairnbook
```

Then run the restore **on its own**, and type the database path at its prompt. Paste nothing under
the prompt: the restore reads the next line you send as the answer.

```bash
sudo -u cairnbook /usr/local/bin/cairnbook restore --db /var/lib/cairnbook/cairnbook.db /var/backups/cairnbook/pre-upgrade-<UTC time>.db
```

When it has printed what it moved, start the server:

```bash
systemctl start cairnbook
```

`<UTC time>` is the stamp from the upgrade. If you no longer have it,
`ls /usr/local/bin/cairnbook.prev-* /var/backups/cairnbook/pre-upgrade-*` lists the names.

Anything written after the upgrade started is in the database that `restore` moves aside
(`cairnbook.db.pre-restore-<UTC time>`), not in the restored one. See [Restore](#restore).

**The old binary runs the restore, after you put it back.** `restore` opens the copy it has
placed with the binary that runs it, and that opening migrates the copy up to that binary's
schema. So the new binary's `restore` of a pre-upgrade backup places the old database and then
upgrades it again. If you swap the order, restoring first and putting the old binary back
afterwards, the database is at the new version and the old server refuses to start with
`database is at schema version N, newer than this build (M)` (the log line starts
`cairnbook serve: open the database: store: migrate <path>: `). It is recoverable, and the backup
file is not changed. On a real server the old binary has been started and has failed, and
`Restart=on-failure` makes systemd start it again and again, so run `systemctl stop cairnbook`
first. Then put the old binary back, if it is not back already, and run the `restore` line again
with it. Then `systemctl start cairnbook`, and check with `journalctl -u cairnbook -n 20`. Wait a few seconds between the two restores: the moved-aside file's name
carries the time to the second, and a second restore in the same second stops with `the name ...
is taken` and changes nothing.

**Upgrade note: Accounts (M6.6 phase B, migration 0012).** Migration 0012 adds the users,
account-events and user-session tables and changes the key table. It is **one-way**: the
previous binary cannot read the new schema.

The order is: **back up, upgrade, run `cairnbook user add <name> --admin`, sign in, review the
keys.** The wiki's [Upgrade page](https://github.com/djm56/cairnbook/wiki/Upgrade), section
"Upgrading to Accounts", has the same steps; change both together.

1. **Back up.** Use the block above, which stops the server, keeps the old binary and backs up
   before anything is installed. Keep the stamp it sets (`STAMP`) as a value you have written
   down, not only as a shell variable. If it is lost, `ls /var/backups/cairnbook/pre-upgrade-*`
   lists the backups and `ls /usr/local/bin/cairnbook.prev-*` the kept binaries, and the stamp is
   the part of the name after `pre-upgrade-` or `prev-`.
2. **Upgrade.** The block above installs the new binary and starts the server; migration 0012
   runs at that start.
3. **The first admin.** On the server, as the service user, with the server running or not:

   ```bash
   sudo -u cairnbook /usr/local/bin/cairnbook user add <name> --db /var/lib/cairnbook/cairnbook.db --admin --generate
   ```

   It prints a one-time password on standard output, once, and on standard error
   `cairnbook user add: the admin now owns N key(s) that had no owner`. `--password-stdin` takes
   a password piped in instead; a terminal is refused. That password is not one-time, and the
   admin has no forced change.
4. **Sign in** at `/ui/signin` with the name and the password. For the one-time password of
   `--generate`, the page asks for a new password at once (12 characters or more, not the
   username). A `--password-stdin` admin goes straight to the dashboard.
5. **Review the keys** at `/ui/admin/keys`: revoke those no longer used, and move the rest to
   the people who use them (make the users at `/ui/admin/users` first).

- **Take a backup first, and try the upgrade on a copy.** To rehearse, copy the backup to another
  path, run the new binary's `cairnbook key list --db <copy>` against the copy (any key command
  migrates it), and check the keys are all there. Do not point a rehearsal at the live file.
  [M66-ACCOUNTS-CHECK.md](M66-ACCOUNTS-CHECK.md) is the operator's check of the upgrade and the
  rollback on a throwaway server.
- **Rollback** is the one above: stop the service, put back the previous binary, run
  `cairnbook restore` with the pre-upgrade backup, and start it. **The restore is run by the
  previous binary, after it is put back:** the new binary's `restore` migrates the restored copy
  to the new schema again, and the previous binary then refuses it with `database is at schema
  version 12, newer than this build (11)`. The recovery is in the paragraph above: put the
  previous binary back and restore again. Anything written after the upgrade started is lost from
  the live database, as for any migration.
- **Every web session is signed out by the upgrade**, because the session table is replaced.
  Each person signs in again, with an API key or, once a user exists, with a password.
- **Existing keys keep working.** The migration changes no key, and no key has an owner yet.
  An agent key in a `client.env` file works as before. The first `user add --admin` makes that
  admin the owner of every key without one, revoked keys included, in the same transaction;
  the command prints how many. A later `user add --admin` finds none to take.
- **Password sign-in is on (phase C).** The users store, the account actions and the
  server commands (`cairnbook user add|list|unlock|reset-password`, `key add --owner`) came
  with migration 0012, and the web UI now accepts a password: a user made with `user add`
  signs in on the sign-in page, and changes their password and makes their own keys at
  `/ui/account`. Key sign-in stays beside it until M8. Until a user exists, `key add` works with
  no `--owner`. Once any user exists it is refused without one (`a key needs an owner once a user
  exists: name the owner`), and the scope must be one the owner's role allows. So make no user on a
  server that still mints ownerless keys unless you mean to.
- Key names and user names now compare without regard to case. A new key whose name differs
  from an existing key's or user's only in case is refused.

**Upgrade note: Redact and project archive (M6.7 item 3, migrations 0013 and 0014).** The two
migrations run at the first start. They are **one-way**: the previous binary refuses the database
(`database is at schema version 14, newer than this build`), and the search index is written in a
format that SQLite older than 3.42 cannot read. Use the upgrade block above, which backs up first.

- **Rollback is a restore of the pre-upgrade backup**, as above, and it brings back every secret
  that was redacted after the upgrade. Redact again after a rollback and a second upgrade.
- **Migration 0013 rebuilds the search index** (so that the index forgets text it kept from before)
  and replaces one trigger (a decision note may become `[redacted]`, nothing else about it may
  change). Measured on a test database, the rebuild took 211 ms for 44,000 rows in a 35 MB file
  and 675 ms for a 111 MB file. It writes into the `-wal`: 6.1 MB for a 61.7 MB file (40,000 notes),
  about a tenth of the file, and the server then empties the `-wal` at the end of the start. **Keep
  free disk space of at least the size of the database** (the pre-upgrade backup needs that anyway):
  a full disk makes the migration fail and roll back, and the server then does not start, on the
  database as it was.
- **Migration 0014** adds one column to `projects` (`archived_at`) and rewrites nothing.
- **The old text from before the upgrade** stays in free pages of a database that was in use, until
  the compaction in [Redacting a secret](#compacting-a-database-that-was-in-use-before-the-upgrade)
  has run. Run it once, after the upgrade, if you will redact.
- **Archive a project** at Admin > Projects. It is hidden from the project lists and the menu
  (the web UI, `project_list` of the API and the CLI) and nothing of it is deleted; unarchive puts
  it back. Archive is a view filter, not a lock (the operator's decision of 2026-12-24): agents
  can still write to an archived project, and the Search page still finds its tasks (the Tasks
  page's title-and-goal filter does not). Its tasks are left out of
  the task lists that span projects by default (the Tasks page with no project filter, the
  dashboard's running list and its running and blocked counts, and `task_browse` without a
  project); a task list filtered to the project still shows them, and `task_browse` takes
  `include_archived: true` to keep them in a list across projects.
