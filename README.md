# OpenSRO Console

An open-source admin console for [OpenSRO](https://github.com/opensro-dev/opensro)
private servers. Not tied to any one server - point it at your own
deployment and it works.

It is two pieces:

- **The control-agent** (`cmd/opensro-console-agent`) - a small binary you
  run on the same machine as your OpenSRO server. It talks to OpenSRO's
  own admin APIs (which only ever listen on `127.0.0.1` by design) and
  exposes them, behind a login, as a remote-reachable web console.
- **The console web UI** (`web/`) - served by the control-agent itself;
  open it in a browser from anywhere you can reach that machine.

Nothing here is specific to one person's server. Every path, token and
address is discovered or generated the first time you run it, against
whatever OpenSRO checkout you point it at.

## Why this is open source

The control-agent holds real power over your server (it can create
accounts, grant silk and items, change seasonal/mall settings, and
start/stop the server process). Before you run a binary like that,
you should be able to read exactly what it does. Every HTTP call it
makes to your own server is in `internal/opensroapi/` - short, readable
files, no obfuscation, no phone-home. If you don't trust a prebuilt
binary (reasonable!), build it yourself from this source with a
standard Go toolchain: `go build ./cmd/opensro-console-agent`.

## Security model, honestly stated

- The control-agent's own web UI (`ListenAddr`, e.g. `0.0.0.0:7890`) is
  **not** encrypted or firewalled by this project itself. You are
  expected to reach it the same way you'd reach any other admin tool on
  your box: a reverse proxy with TLS, a VPN, Tailscale, SSH port
  forwarding, or similar. This mirrors how the original SRO Console was
  reached remotely.
- Console logins are separate from game accounts, stored as bcrypt
  hashes in `opensro-console.json` (0600 permissions).
- The control-agent never touches, reads or overwrites a token your
  server is already using. At setup it only creates a token file if one
  doesn't exist yet.
- Every action taken through the console (grants, kicks, settings
  changes) is recorded with the console admin's name in OpenSRO's own
  audit trail - not just logged somewhere only the console can see.

## First-time setup

On the same machine as your OpenSRO checkout:

```sh
go build -o opensro-console-agent ./cmd/opensro-console-agent
./opensro-console-agent -setup
```

The wizard will ask for:

1. Your OpenSRO checkout's `apps/server` directory.
2. The shard ID you're administering (default `global-official`).
3. The address the console should listen on (default `0.0.0.0:7890`).
4. A username and password for your first console admin login.

It then generates (only if they don't already exist):

- The shard's `operator-token` file, which GameWorld's operator and
  settings APIs already expect.
- A new `provisioning-token` file for the Agent's account-creation API.

**One manual step the wizard can't do for you:** if your Agent's
launch script doesn't already set `SRO_AGENT_PROVISIONING_TOKEN_PATH`,
the wizard will print the exact line to add (and the matching
`SRO_AGENT_PROVISIONING_ADDR` if you've changed it from the default).
Add it and restart your Agent once. After that, everything is fully
remote - you won't need to touch the server machine by hand again for
day-to-day admin.

Then start it for real:

```sh
./opensro-console-agent -repo /path/to/your/opensro/checkout
```

Open `http://<that machine>:7890` (through whatever secure tunnel you
set up) and sign in.

## What each tab does

| Tab | Backed by | Notes |
|---|---|---|
| Server | starts/stops `pnpm local`; reports whether Agent, GameWorld, and the Vite edge are each answering on their expected ports | v1 manages the stack as one unit; see `internal/procmanager` for why |
| Accounts | the Agent's provisioning API | create, look up, enable/disable |
| Silk & items | GameWorld's operator API | grant silk/items, look up a character, kick |
| Seasonal & mall | GameWorld's settings API | live toggles for Halloween/Christmas events and several mall switches (starter silk, avatars, extra goods, transport/ride speed) |
| Updates | `git`/`pnpm` in your checkout | pull latest + rebuild; does not auto-restart the server |

**Item mall pricing and which items are offered are not in the
Settings tab.** That catalogue is an authored Go source file in the
OpenSRO server itself (`item/commerce/mallcategories.go`), not a live
database row - changing it means editing that file and shipping the
change through an update, the same as any other server-side balance
change.

### Granting items: search, don't memorize codenames

"Silk & items" used to have a bare "Item codename" text box - usable
only if you already knew the exact internal name (e.g.
`ITEM_MALL_REINFORCE_WEAPON_INC_1_SCROLL`). It's now a type-ahead
search by display name or codename, backed by `internal/itemcatalog`
and a new `GET /api/items?q=&limit=` route.

That package deliberately does **not** parse OpenSRO's
`itemdata*.txt`/`textdataname.txt` itself - it shells out to OpenSRO's
own `apps/server/cmd/tools/sro-item-catalog` (via `go run`, from
`cfg.OpenSROServerDir`) and caches the JSON it prints. That tool
already reads the real textdata the same way the server and its GM
command composer do, so this can't drift out of sync with OpenSRO's
own column layout. Results are cached in memory for the life of the
process (OpenSRO's own item data only changes with a server restart
anyway); the first search after a cold start waits on the first `go
run`, which compiles against the whole server module and can take real
seconds.

**Real icon thumbnails.** The old SRO Console's item picker showed a
thumbnail per item; this one now does too. OpenSRO's `icon` value
(e.g. `item\etc\mall_reinforce_weapon_inc_scroll.ddj`) resolves to a
served image at `/assets/images/Media_extracted/...texture` in the
game client - a custom NTX container (20-byte header, then a raw BGRA
or DXT1/3/5-compressed DDS body), not a format a plain `<img>` tag can
show as-is. `internal/icondecode` is a from-scratch, stdlib-only Go
port of OpenSRO's own `scripts/core/native_texture.py` reference
decoder (cross-validated pixel-for-pixel against Pillow's DDS decode
of synthetic fixtures before being wired in); `internal/iconproxy`
fetches the `.texture` file straight from the Vite dev server already
running on the same box (`cfg.ViteAddr`, default `127.0.0.1:5180`),
decodes it, and caches the PNG. `GET /api/items/icon?icon=<value>`
serves it. No OpenSRO server code or runtime behavior is touched for
any of this - it reads the same static file a player's own browser
already gets served.

**Category and level filters**, matching the old tool's filter
dropdown and level spinner, are derived the same way: `typeFlags` and
the quad requirement arrays were already in `sro-item-catalog`'s JSON
output, just not parsed into this project's `Item` struct before.
`internal/itemcatalog`'s `categoryOf`/`levelOf` unpack them
client-side - see that package's doc comment for the exact bit layout
and the itemrefs.go comment they were checked against. New `GET
/api/items/categories` and `category`/`minLevel`/`maxLevel` params on
`GET /api/items`.

## Deployed on SweetwaterSRO (Big Dell), as of 2026-12-14

Live and tested end-to-end against the real stack. Notes for the next
person (or session) touching this deployment:

- Binary + config at `C:\OpenSRO-Console` on the laptop (`C:\OpenSRO`
  is the OpenSRO checkout itself, `apps/server` under it).
- Runs as Windows scheduled task **"OpenSRO-Console"** (S4U logon, same
  detached-Session-0 pattern as "SRO Control Service" and
  "OpenSRO-Local-Dev" - survives RDP disconnects). To redeploy a new
  binary: `schtasks /end /tn OpenSRO-Console`, copy the new .exe over,
  `schtasks /run /tn OpenSRO-Console`.
- Listening on `0.0.0.0:7890` (LAN: `http://10.0.0.154:7890`). Not
  forwarded through the router yet - reachable on the LAN/Tailscale
  only, by design, until a deliberate decision is made to expose it
  publicly the way the old SRO Console's port 15900 was.
- **Real-world gotcha found and worked around**: the live server's
  Agent was already running with its own provisioning-token file at
  `.state\cluster\agent-provisioning-token` (a convention this project
  hadn't seen before - the setup wizard's own guess of
  `.state\agent\provisioning-token` was never actually read by this
  deployment's Agent process). Worked around by hand-patching
  `opensro-console.json`'s `provisioningToken` to the real file's
  contents rather than changing the Agent's env vars. The wizard
  itself (`internal/agentconfig/setup.go`) still only knows its own
  convention - if you run `-setup` fresh against a server that already
  has a provisioning token elsewhere, check
  `.state\cluster\agent-provisioning-token` too before trusting the
  wizard's generated path.
- GameWorld had never had an operator-token file before this setup, so
  the whole `OpenSRO-Local-Dev` stack needed one restart for the
  newly-created token to take effect (expected, and the server came
  back up clean - all four ports listening again within ~20s).
- **Real bug found and fixed by testing against this live server**:
  the settings API returns string values for mode-style settings
  (`SRO_CHRISTMAS_EVENT_MODE` is `"winter"`/`"so_ok_2006"`, not a
  number) - `Setting.Value`/`Default` were `float64` and failed to
  decode the whole list on the first string-valued entry. Fixed to
  `any` in `internal/opensroapi/settings.go`.
- Confirmed working against the live deployment: login/session,
  server status (all three components correctly reported up),
  account lookup via the provisioning API, character lookup via the
  operator API (real inventory/gold data came back), the settings
  list (after the fix above), and update-check (correctly detected
  that upstream OpenSRO has newer commits than this deployment's).
  `update/apply` (the actual pull+rebuild) was **not** run during this
  test - that pulls new code and should be a deliberate choice, not
  something that happens as a side effect of testing the console.
- **Redeployed same day** with the item-picker change above (binary
  swapped via `schtasks /end` -> replace `.exe` -> `schtasks /run`, no
  changes to the live game stack itself). Confirmed against the real
  server: `/api/items?q=scroll` returned 103 real matches with correct
  display names (e.g. `+1 accessory enhancement scroll`), and the
  unfiltered catalogue is 8,559 items.
- The scheduled task is actually named **`OpenSRO-Console`** (not
  `OpenSROConsole`), launches
  `C:\OpenSRO-Console\opensro-console-agent.exe -repo C:\OpenSRO`, and
  listens on `7890`, not `8789`/`8791` (those are OpenSRO's own
  internal Agent/GameWorld-control ports the console proxies, not the
  console's own listener) - worth double-checking live with
  `Get-ScheduledTask`/`Get-NetTCPConnection` rather than assumed, since
  a stale assumption here wastes a redeploy cycle. SSH to the laptop
  goes through its Tailscale address `100.102.201.19` (same host as
  `10.0.0.154`) as user `User`, with the key at
  `~/.ssh/sro_laptop` - not `jesterboy38`/`jeste`, which both get
  denied.
- **Redeployed twice more same day**: once for the icon decoder
  (`internal/icondecode`, `internal/iconproxy`), once for the
  category/level filters (`internal/itemcatalog`). Both confirmed
  live: `/` returns `200` and the console's own process restarts
  cleanly on the new binary each time (same stop-task -> `scp` the new
  `.exe` -> rename old to `.bak_<date>` -> rename new into place ->
  start-task cycle as above). The icon decoder was validated locally
  first against synthetic DXT1/DXT3/DXT5/raw-BGRA fixtures (pixel-exact
  vs. Pillow's own decode) before being cross-compiled and deployed.

## Status

Deployed and smoke-tested on one real server (above). Not yet done:
per-process server control (today "start/stop" is the whole stack
together - see `internal/procmanager`'s doc comment for why: OpenSRO's
own `pnpm local` runner mints a signed workload identity and launches
Agent/GameWorld/Vite as one supervised process tree, with no flag to
start a single piece; reimplementing that split safely means
duplicating security-sensitive identity-minting code that isn't
ours - a real decision, not a quick follow-up), a Website integration
for account creation, item-mall catalogue/pricing editing (needs a
server-side rebuild, not a live toggle - see above), and public/remote
access to the console itself (currently LAN-only). See the
issues/TODOs in each package's doc comment for specifics.

Old-tool features confirmed blocked without changes to OpenSRO itself
(no existing API covers them): password reset, character-level
silk-set (as opposed to incremental grant) or GM-level edit, item
removal from a character's inventory, mall price/availability editing,
NPC shop/location editing, alchemy rate editing, and the WorldMap
spawn-location editor.

## License

AGPL-3.0-or-later - see `LICENSE`. This matters specifically because
this is server software: if you run a modified version of this
console as a network service for others, the AGPL requires you to
offer them its source too.
