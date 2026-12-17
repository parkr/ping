# ping

Your very own Google Analytics replacement, without all of the Google.
Simple as pie.

## Motivation

Google Analytics is creepy. It knows where you are, what computer you're
using, what browser you're using, what page you visited, and so on. It has
horizontal data for IP addresses, so Google knows what sites you've visited
across the Internet, for how long, and what your path was. I'm
uncomfortable giving Google all this data. In fact, I even wrote [a blog
post about how to block the various tracking services.](https://blog.parkermoore.de/2014/07/16/dont-like-being-tracked/)

**But**, I wanted to know what my "greatest" hits are. I wanted to see what
people liked and didn't like. Using Google Anayltics isn't an option, but
what about using something much simpler? Enter: ping.

## Ping: What It Is

Ping is a tiny little server that logs three things:

- IP address of visitor
- URL they visited
- When the visit happened

A single tiny JavaScript file that the user requests sends down these three
things and that's all there is to it. As unintrusive as possible, while
still providing insight into the site's strenghts.

It also respects the [Do Not Track header](https://en.wikipedia.org/wiki/Do_Not_Track), which
many browsers now allow users to set for all requests. Complying with this
header is not mandatory, but aligns nicely with our motivation for
respecting users' privacy when they ask for it.

## Installation

Want to run ping? No problem.

```bash
$ go install github.com/parkr/ping/v2/cmd/ping@latest
$ PING_DB=./ping_production.sqlite3 ping -http=127.0.0.1:8972 -hosts=example.com
```

Specify a port (defaults to `8000`) and a database URL and you're off to
the races. Enjoy!

Running behind a proxy? Place a TLS reverse proxy in front of `ping` and
configure it to strip or overwrite untrusted `X-Forwarded-For` headers at
the proxy.

Prefer Docker? We got that too!

```bash
$ mkdir data
$ docker run --rm \
  -p 127.0.0.1:8972:8972 \
  -e PING_DB=/srv/data/ping_production.sqlite3 \
  -v $(pwd)/data:/srv/data:rw \
  parkr/ping:<commit-sha> \
  -http=:8972 \
  -hosts=example.com \
  -baseurl=https://ping.example.com
```

This will save all data to the specified sqlite3 database,
mounted to the container and written back to the host.

On NixOS, three copy-pasteable steps. Add the flake (the `follows` line keeps
you to one nixpkgs):

```nix
# flake.nix
inputs.ping = {
  url = "github:parkr/ping";
  inputs.nixpkgs.follows = "nixpkgs";
};
# ...and in your nixosSystem:
modules = [ inputs.ping.nixosModules.default ./configuration.nix ];
```

Enable it:

```nix
# configuration.nix
services.ping = {
  enable = true;
  hosts = [ "example.com" ];            # sites allowed to report; add :port if not 80/443
  baseUrl = "https://ping.example.com"; # where /ping.js calls back to
};
```

Put TLS in front (ping listens on `127.0.0.1:8000`):

```nix
security.acme = { acceptTerms = true; defaults.email = "you@example.com"; };
services.nginx = {
  enable = true;
  recommendedProxySettings = true; # passes the visitor's IP in X-Forwarded-For
  virtualHosts."ping.example.com" = {
    enableACME = true;
    forceSSL = true;
    locations."/".proxyPass = "http://127.0.0.1:${toString config.services.ping.port}";
  };
};
```

Upgrade with `nix flake update ping`. The database is
`/var/lib/ping/ping_production.sqlite3`. Other options (`port`, `listenAddress`,
`openFirewall`, `user`, `group`, `stateDirectoryMode`, `package`) are documented
in [`nix/module.nix`](nix/module.nix).

Then, load the script on your pages in the HTML:

```html
<script src="https://domain.for.ping.server/ping.js" type="text/javascript"></script>
```

Every page will load this `/ping.js` path from the `ping` server and will
log the result to your sqlite3 database in the `visits` table.

If you set the `-hosts` flag for the `ping` executable, you can limit which
hostnames will be logged. This is a security feature to ensure your sqlite3
database doesn't bloat with unwanted data from sites you don't want to
track. For example, adding the flag `-hosts=example.com,my-site.com,mysite.rocks`
will only log visits to your database for visits to `example.com`,
`my-site.com`, and `mysite.rocks`. Of course, these sites have to load the
javascript path as specified above, so this will only work for sites you
control.

## Go Library API

`ping` targets Go 1.26+ (`github.com/parkr/ping/v2`) and exposes these exported entry points:

- `github.com/parkr/ping/v2` (`package ping`):
  - `func Initialize(connection string) error` and `func Close() error` open and close the SQLite writer connection and read-only WAL reader pool.
  - `func ParseTrustedProxies(raw string) ([]netip.Prefix, error)` parses comma-separated IP addresses or CIDRs.
  - `func NewHandler(allowedHosts []string, pingBaseURL string) *http.ServeMux` builds an HTTP handler trusting loopback proxies (`127.0.0.1/32`, `::1/128`), with `/all` disabled.
  - `func NewHandlerWithTrustedProxies(allowedHosts []string, pingBaseURL string, trustedProxies []netip.Prefix) *http.ServeMux` honors `X-Forwarded-For` only from `trustedProxies`, with `/all` disabled.
  - `func NewHandlerWithAdminToken(allowedHosts []string, pingBaseURL, adminToken string) *http.ServeMux` enables Bearer-authenticated `/all` when `adminToken` is non-empty, trusting loopback proxies.
  - `func NewHandlerWithAdminTokenAndTrustedProxies(allowedHosts []string, pingBaseURL, adminToken string, trustedProxies []netip.Prefix) *http.ServeMux` configures both `adminToken` and `trustedProxies`.
  - `func NewHostAuthMiddleware(allowedHosts []string, nextHandler http.Handler) http.Handler` enforces `Referer` host allowlisting.
- `github.com/parkr/ping/v2/database` (`package database`):
  - `func Initialize(connection string) (*sqlx.DB, error)` opens the single-connection SQLite WAL writer handle (`SetMaxOpenConns(1)`) and initializes the schema and indexes; `func InitializeForTest() (*sqlx.DB, error)` opens an in-memory database for tests.
  - `func InitializeReadOnly(connection string) (*sqlx.DB, error)` opens a bounded read-only SQLite WAL reader pool (`mode=ro`, `PRAGMA query_only=1`, `busy_timeout=5000`).
  - `type Visit`, `func Get(db *sqlx.DB, id int) (Visit, error)`, `func (v *Visit) Validate() error`, `func (v *Visit) Save(db *sqlx.DB) error`, and `func (v *Visit) String() string` validate, persist, and load visits.
- `github.com/parkr/ping/v2/analytics` (`package analytics`):
  - `func CountsForHostPath(db *sqlx.DB, host string, path string) (views int, visitors int, err error)`, `func ViewsForHostPath(db *sqlx.DB, host string, path string) (count int, err error)`, and `func VisitorsForHostPath(db *sqlx.DB, host string, path string) (count int, err error)` query view and unique-visitor counts.
  - `func PathsPage(db *sqlx.DB, limit, offset int) ([]string, error)`, `func HostsPage(db *sqlx.DB, limit, offset int) ([]string, error)`, and `func ListDistinctColumnPage(db *sqlx.DB, col string, limit, offset int) ([]string, error)` fetch paginated distinct paths or hosts (up to 1000 rows).
  - `func AllPaths(db *sqlx.DB) (paths []string, err error)`, `func AllHosts(db *sqlx.DB) (hosts []string, err error)`, and `func ListDistinctColumn(db *sqlx.DB, col string) (entries []string, err error)` fetch up to 1000 distinct paths or hosts.
  - Query constants: `QueryVisitorsPerHostPath`, `QueryVisitsPerHostPath`, `QueryCountsPerHostPath`, `QueryAllPaths`, and `QueryAllHosts`.
- `github.com/parkr/ping/v2/jsv1` (`package jsv1`):
  - `func Write(w http.ResponseWriter, code int)` and `func Error(w http.ResponseWriter, code int, err string)` write v1 no-op and JSON-escaped `console.error(...)` JavaScript responses.
  - `type StatsScript`, `func NewStatsScript(pingBaseURL string) *StatsScript`, and `func (s *StatsScript) Write(w http.ResponseWriter)` pre-render and serve `/stats.js`; `func WriteStats(w http.ResponseWriter, pingBaseURL string)` writes `/stats.js` directly.
- `github.com/parkr/ping/v2/jsv2` (`package jsv2`):
  - `type Script`, `func NewScript(pingBaseURL string) *Script`, and `func (s *Script) Write(w http.ResponseWriter, code int)` pre-render and serve the v2 tracking script targeting `<pingBaseURL>/submit.js` (or `window.location.origin` when empty); `func Write(w http.ResponseWriter, code int, pingBaseURL string)` writes it directly.

## Development & Benchmarks

Run tests with the race detector, `go vet`, and hot-path benchmarks (CGO is required by `go-sqlite3`):

```bash
$ go vet ./...
$ go test -count=1 -race ./...
$ go test -run=^$ -bench=. -benchtime=1x ./...   # benchmark smoke check (run in CI)
$ go test -run=^$ -bench=. -benchmem ./...       # full benchmarks
```

