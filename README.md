# newtron

> **Note:** **newtron** is a personal project that demonstrates the
> architectural ideas in [DESIGN_PRINCIPLES.md](docs/DESIGN_PRINCIPLES.md)
> by building software that lives by them, validated against virtual
> topologies. It is not trying to be a complete network automation
> solution — features exist where they exercise the principles. It is
> not intended for production use.
>
> **Provenance & rights.** **newtron** is a personal project by Aldrin
> Isaac, built on personal time with personal equipment and personal
> tools. The ideas it explores were accumulated and put to practice long
> before my current role; newtron was conceived, designed, and built
> independently of any current-employment work.
> Copyright © 2025-2026 Aldrin Isaac. All rights reserved — no license
> is granted for use, copy, modification, or redistribution. See
> [NOTICE](NOTICE) for details. See [docs/PROVENANCE.md](docs/PROVENANCE.md)
> for a curated record of the project's substantive basis and method of
> production.

## Origin

At the start of 2026, retinal detachment surgery put me on the bench
— and on my right side, fifty minutes of every hour, on doctor's
orders. Weeks of no exertion meant I was useless around the house,
with evenings and weekends to fill. So I started a side project —
partly to dust off network-automation muscles I hadn't flexed in a
while, partly to learn what AI-driven development actually feels like
by building something real.

The output is [DESIGN_PRINCIPLES.md](docs/DESIGN_PRINCIPLES.md) —
opinionated network automation, distilled from a career of doing this
work and applied, fresh, to SONiC.

If you've ever wrestled with the gap between what your automation
thinks the network is and what it actually is, this might resonate.
There's more than one way to bake a cake — this is my recipe.

A happy side effect: the proof-of-concept code, newtron, is also a
low-friction way to kick the tires with SONiC.

<p align="center">
  <sub>Ron, the Newt</sub>
  <br/>
  <img src="newt.png" alt="Ron, the Newt — the newtron mascot" width="280"/>
</p>

**newtron** explores safe, opinionated network automation for SONiC.
Every unit of configuration gets one pattern — validated before it is
written, verified after, and reversible by design. **newtron** is also
about making SONiC accessible to more people.

Every piece of SONiC configuration — a VLAN, a BGP session, a service
binding, an ACL — can be configured many ways. **newtron** offers one
pattern for each. The pattern is the opinion. What you build from those
patterns — the topology, the overlays, the scale — is your design.

**newtron** doesn't just generate configuration — it delivers each
primitive safely. Every CONFIG_DB entry is validated against a schema
derived from SONiC's YANG models before it reaches the device — invalid
values never land. Every write is verified by re-reading what was
written — silent failures don't go unnoticed. Each operation records
what it did on the device itself, and has an opposite that removes what
it created. A change that is interrupted part-way does not hide: the
device no longer matches its own records, and **newtron** refuses to
write to it again until the two agree.

## Have 10 Minutes? See It Work

Requires Linux x86_64, Go 1.24+, KVM/QEMU, and ~2 GB disk for the SONiC image.

```bash
scripts/getting-started.sh
```

The script walks you through downloading the SONiC community VM image,
building **newtron**, deploying a single-switch lab, and applying your first
service — step by step, with explanations at each stage.

Or run the steps yourself:

```bash
# 1. Get the SONiC community image (pinned to the 202505 stable branch — the
#    same image scripts/getting-started.sh uses; `branchName=master` may pick
#    up a build that fails to boot or hasn't been validated by the suites)
mkdir -p ~/.newtlab/images
curl -fSL "https://sonic-build.azurewebsites.net/api/sonic/artifacts?branchName=202505&platform=vs&buildId=1057313&target=target/sonic-vs.img.gz" \
  | gunzip > ~/.newtlab/images/sonic-vs.qcow2

# 2. Build
make build

# 3. Start the aggregated server (newtron + newtrun + newtlab in one process
#    on :18080). Must start BEFORE the deploy so `newtlab deploy --monitor`
#    can read live link telemetry — newtlink pushes per-link byte counters
#    to newt-server every 5 seconds and the deploy monitor renders them.
bin/newt-server &  # auto-discovers every networks/<name>/topology.json
NEWT_SERVER_PID=$!
sleep 2 && kill -0 $NEWT_SERVER_PID || { echo "newt-server failed to start"; exit 1; }

# 4. Deploy a single-switch lab
bin/newtlab deploy 1node-vs --monitor  # live status during deploy

# 5. Tell the newtron CLI which network to work on
export NEWTRON_NETWORK_ID=1node-vs

# 6. Prepare the switch: put SONiC in the mode newtron needs, then write
#    the device baseline (identity, loopback, BGP) that services build on
bin/newtron switch1 init
bin/newtron switch1 device setup --bgp-asn 65001 --type LeafRouter --hwsku Force10-S6000 -x

# 7. Preview a service
bin/newtron switch1 service apply Ethernet0 transit --ip 10.1.0.0/31 --peer-as 65002
```

By default, **newtron** shows what it _would_ write to CONFIG_DB — every table, key, and field. Long values are truncated below with `…`; real output prints them in full:

```
Applying service 'transit' to interface Ethernet0...

Derived configuration:
  Neighbor IP: 10.1.0.1

Operation: interface.apply-service
Device: switch1
Changes to CONFIG_DB:
  [ADD] NEWTRON_INTENT|interface|Ethernet0|service → map[… bgp_neighbor:10.1.0.1 bgp_peer_as:65002 ip_address:10.1.0.0/31 operation:apply-service peer_group:TRANSIT service_name:TRANSIT service_type:routed state:actuated]
  [ADD] NEWTRON_INTENT|interface|Ethernet0 → map[… operation:interface-init state:actuated]
  [ADD] NEWTRON_INTENT|service|TRANSIT → map[… operation:deploy-service service_name:TRANSIT state:actuated]
  [ADD] BGP_PEER_GROUP|default|TRANSIT → map[admin_status:up]
  [ADD] BGP_PEER_GROUP_AF|default|TRANSIT|ipv4_unicast → map[admin_status:true]
  [ADD] NEWTRON_INTENT|device → map[_children:service|TRANSIT … operation:setup-device state:actuated type:LeafRouter]
  [ADD] NEWTRON_INTENT|device → map[_children:service|TRANSIT,interface|Ethernet0 … operation:setup-device state:actuated type:LeafRouter]
  [ADD] NEWTRON_INTENT|interface|Ethernet0 → map[_children:interface|Ethernet0|service … operation:interface-init state:actuated]
  [ADD] NEWTRON_INTENT|device → map[_children:service|TRANSIT,interface|Ethernet0,interface|Ethernet0|service … operation:setup-device state:actuated type:LeafRouter]
  [ADD] NEWTRON_INTENT|service|TRANSIT → map[_children:interface|Ethernet0|service … operation:deploy-service service_name:TRANSIT state:actuated]
  [ADD] INTERFACE|Ethernet0
  [ADD] INTERFACE|Ethernet0|10.1.0.0/31
  [ADD] BGP_NEIGHBOR|default|10.1.0.1 → map[admin_status:up asn:65002 local_addr:10.1.0.0 peer_group_name:TRANSIT]
  [ADD] BGP_NEIGHBOR_AF|default|10.1.0.1|ipv4_unicast → map[admin_status:true]

DRY-RUN: No changes applied. Use -x to execute.
```

Two kinds of line are in that list. The `INTERFACE` and `BGP_*` lines are
the configuration SONiC acts on. The `NEWTRON_INTENT` lines are
**newtron**'s own records of what it was asked to do, stored on the switch
beside the configuration they explain. Each record names what it depends
on, which is why the device's record appears more than once: it is
rewritten each time something new is attached to it.

These aren't templates rendered from Jinja. **newtron** computed them by running
its operations against the node's spec — AS 65001, loopback 10.0.0.1,
the transit service spec, and the /31 address you provided. The same code
path runs against a live device or offline, with no device at all.

Add `-x` to execute. **newtron** writes the entries, then re-reads each
one to verify it landed:

```
$ bin/newtron switch1 service apply Ethernet0 transit --ip 10.1.0.0/31 --peer-as 65002 -x
...
Changes applied successfully.
Verifying... OK (10/10 entries verified)
```

Now ask whether the switch holds what **newtron** expects, take the service
off again, and ask once more:

```
$ bin/newtron switch1 intent drift

Drift Report for switch1: CLEAN
No drift detected in newtron-owned tables.

$ bin/newtron switch1 service remove Ethernet0 -x
...
Changes applied successfully.
Verifying... OK (12/12 entries verified)

$ bin/newtron switch1 intent drift

Drift Report for switch1: CLEAN
No drift detected in newtron-owned tables.
```

The removal took out everything the apply put in — the address, the BGP
neighbor, the peer group, and the records — and nothing else.

Tear down when done:

```bash
bin/newtlab destroy 1node-vs
```

**Next:** run a real test suite. See [`docs/newtrun/howto.md`](docs/newtrun/howto.md) §2 (Quick Start) — it walks through starting `newt-server`, picking a suite, and watching the run.

## Using Claude Code with newtron

[Claude Code](https://claude.com/claude-code) can set up the entire environment
for you — build, download the SONiC image, deploy a lab, and run your first
operation — with status updates along the way.

```bash
# Install Claude Code
npm install -g @anthropic-ai/claude-code

# Sign in to your Claude account
claude login

# Clone and start
git clone https://github.com/aldrin-isaac/newtron.git && cd newtron && claude
```

Claude Code reads the project configuration on startup, detects a fresh clone,
and walks through the full setup automatically. When it's done, you have a
built project, a running SONiC lab, and an oriented AI assistant ready to work.

## Explore Without VMs

You can explore **newtron**'s specs and dry-run output without deploying
any SONiC devices. Build, start the server, and browse one of the shipped
networks:

```bash
make build
bin/newt-server &  # auto-discovers every network under networks/
export NEWTRON_NETWORK_ID=1node-vs

bin/newtron service list                               # List defined services
bin/newtron service show transit                       # Show one service
bin/newtron switch1 --topology vlan create 100         # Dry-run against the offline node
```

`--topology` works on the node as `topology.json` describes it, with no
switch behind it — the same operations, computing the same CONFIG_DB
entries. If you go on to deploy the lab, run `bin/newtron switch1 intent
reload` first to discard the offline work; the server will not operate
on the live switch while it is pending.

The same operations are available as HTTP endpoints:

```bash
curl localhost:18080/newtron/v1/networks/1node-vs/services                   # List services
curl localhost:18080/newtron/v1/networks/1node-vs/nodes/switch1/interfaces   # List interfaces
curl localhost:18080/newtron/v1/networks/1node-vs/topology/nodes             # List devices
```

## How It Works

Spec files describe what the network should look like. Services define
what an interface does (transit peering, L2 bridging, IRB, EVPN overlay).
VPN specs define overlay parameters. Route policies and filters control
path selection. Node specs identify each switch — AS number, loopback
IP, platform, EVPN peers. When you apply a service to an interface,
**newtron** resolves the service against that node's spec to produce
device-specific CONFIG_DB entries.

```
networks/<name>/
├── network.json        # Services, VPNs, filters, routing policy, QoS
├── topology.json       # Devices, links, and the steps that build each switch
├── zones/              # Per-zone overrides of network-wide definitions
└── nodes/              # Per-device: loopback IP, ASN, zone, EVPN peers
    ├── spine1.json
    └── leaf1.json

platforms/              # Platform definitions, shared by every network
```

**What you can configure.** VLANs, VRFs, ACLs, QoS, LAGs, EVPN overlays,
static routes, route policies, prefix lists. Each has one pattern — one
opinion about how that unit of configuration should look in CONFIG_DB.
Routing currently uses all-eBGP — hop-by-hop for the underlay,
loopback-to-loopback for EVPN peers. ASN assignment is per-node:
every leaf can have a unique ASN, or switches in a spine tier can share one.

**Every service binds to an interface.** The interface is where abstract
intent meets physical infrastructure — the unit of lifecycle (apply, remove,
refresh), the unit of state (one service binding or none), and the unit of
isolation (services on different interfaces don't affect each other).

**Every operation has an opposite.** Apply and remove. Create and
delete. Bind and unbind. What was applied is recorded on the device, so
a removal works from the device's own account of what is there. Something
several services share — a VLAN, a VRF, a BGP peer group — is created
with its first user and removed with its last. Without this, CONFIG_DB
entries accumulate with no way to clean them up.

**Every write records an intent.** From those records and the specs,
**newtron** derives what CONFIG_DB *should* look like. `intent drift`
compares that expected state against the actual device. `intent
reconcile` closes the gap. An edit made to CONFIG_DB behind **newtron**'s
back is detected as drift, not silently accepted, and **newtron** refuses
further writes to that device until it is reconciled.

**The network converges to its specifications, but not by itself.**
Changing a production network is a decision, and it belongs to the
operator. A definition that is already deployed may be changed on purpose;
either way, forcing the network to follow can disrupt the people using
it. So while what is deployed does not match the specification,
**newtron** resists further change on the affected devices, and the
operator chooses: reconcile to the change, and possibly disrupt users,
or restore the original definition, which leaves the running network as
it is.

**What is meant to change while deployed is named by its content.** A
service's filter becomes an ACL whose name ends in a hash of its rules.
Edit the filter and the result is a new ACL beside the old one, not an
old one rewritten under live traffic, so interfaces can move across one
at a time. The naming is in place today; leaving each deployed service on
its old ACL until it is refreshed is not yet finished.

## Architecture

**One object, three states.** Most automation systems maintain two
representations of a device — one for intent, one for reality — and
synchronize them by hope. **newtron** uses one: the Node, a software
object that represents a device. Built from the steps in `topology.json`
with no device attached, it is the expected configuration, computed
offline. Given a connection, it delivers that configuration to a switch
that is being built or rebuilt. Initialized from the intent records
stored on the device itself, it is what that device should hold, checked
against what it does hold before every write. Same type, same methods,
same code path.

**Intent lives on the device.** Every operation records what it did
on the device itself — not in an external store. After a crash, a
reboot, or a lost connection, the device's own records, read with the
specs, are sufficient to reconstruct the expected state. Those intents
can also be saved to `topology.json`, which holds the steps that build
each switch — so a device that is lost altogether can be rebuilt from
them. The common example is RMA: replace a switch, replay its stored
intents, and the new device converges to the same state as the old one.

**Redis-first.** All device interaction goes through SONiC's Redis
databases. CONFIG_DB writes use a native Go Redis client over SSH-
tunneled connections — not SONiC `config` commands. Route verification
reads APP_DB. ASIC programming checks traverse ASIC_DB. Health checks
read STATE_DB. Device shell access is a documented exception, not a
normalized path.

**One code path.** Online operations against a live device and offline
topology provisioning run the same code. There is no template engine,
no separate provisioning pipeline — the operations *are* the
provisioning.

## Verification

Every mutating operation produces a **ChangeSet** — an ordered list of
CONFIG_DB mutations that serves as dry-run preview, execution receipt,
and verification contract. After execution, **newtron** re-reads every
entry it wrote and diffs against the ChangeSet. If anything is missing
or wrong, you know immediately.

Beyond its own writes, **newtron** observes but does not judge. It reads
APP_DB routes, resolves ASIC_DB SAI chains, and returns structured health
reports from STATE_DB — but these are data, not verdicts. Cross-device
assertions (did the route propagate? is the fabric converged?) belong to
the test orchestrator, not to the device tool. **newtron** gives you the
observations; you decide what they mean.

## Testing Infrastructure

Proving the primitives work requires running them against real SONiC
software. Beyond testing newtron itself, this infrastructure helps
discover SONiC issues before they show up on a real network —
though platform-dependent behavior still requires real devices.

**newtlab** deploys QEMU virtual machines and wires them into topologies
using userspace networking — no root, no Linux bridges, no Docker. Every
packet between VMs passes through **newtlink**, a Go bridge that handles
Ethernet frames in userspace. Topologies can span multiple servers.

**newtrun** executes YAML test scenarios end-to-end. The CLI is a thin
client over the **newtrun engine** inside **newt-server**, which owns
the run registry and calls the **newtron engine** for every device
operation. Both engines run in the same process, and the newtrun engine
still reaches the newtron engine through the HTTP API, the same way
every other client does. Each scenario is a sequence of HTTP calls
(provision a device, check BGP sessions, verify CONFIG_DB entries)
and host commands (ping across VMs, run traffic generators) that
exercise the primitives in concert.

A full 2node-vs-service run looks like this. Prereq: newt-server running (`bin/newt-server &` — auto-discovers every network); the lab will be deployed automatically by the runner unless `--no-deploy` is set.

```
$ bin/newtrun start 2node-vs-service --server http://localhost:18080
newtrun: started suite 2node-vs-service at 2026-12-30T23:02:35-08:00
newtrun: 7 scenarios

  1  boot-ssh  (9 steps)
  2  provision  (6 steps)
  3  verify-health  (4 steps)
  4  dataplane  (20 steps)
  5  rollout-admin-status  (3 steps)
  6  deprovision  (17 steps)
  7  verify-clean  (48 steps)

  [1/7] boot-ssh
          PASS (1m41s)

  [2/7] provision
          PASS (3m21s)

  [3/7] verify-health
          PASS (15s)

  [4/7] dataplane
          PASS (54s)

  [5/7] rollout-admin-status
          PASS (3s)

  [6/7] deprovision
          PASS (6s)

  [7/7] verify-clean
          PASS (<1s)

---
newtrun: 7 scenarios — 7 passed, 0 failed, 0 errored, 0 skipped (7m0s)
```

See [`docs/newtrun/howto.md`](docs/newtrun/howto.md) §2 for the full Quick Start (commands to start each server, what `--server` flags mean, how to monitor a running suite).

### What Has Been Validated

Shipped test suites, validated on the free community sonic-vs image:

| Suite | What it tests |
|-------|---------------|
| 1node-vs-architecture | Intent DAG, drift detection, reconciliation, dry-run, operational symmetry |
| 1node-vs-basic | Boot, setup, service-lifecycle, VLAN/VRF, verify-clean, plus actuated-mode projection scenarios |
| 1node-vs-config | CLI lifecycle: apply/remove/refresh services in loopback mode |
| 2node-vs-primitive | Disaggregated operations: VLAN/VRF lifecycle, service apply/remove, BGP, LAGs, ACLs, QoS, static routing |
| 2node-vs-service | Full service lifecycle: provision → health → dataplane → deprovision → verify-clean |
| 2node-vs-drift | Drift detection and delta reconciliation |
| 2node-vs-drift-actuated | Actuated mode: intent replay, drift guard, full reconciliation |

Every platform bug encountered along the way is documented in
[`docs/rca/`](docs/rca/) — root-cause analyses covering frrcfgd,
orchagent, SAI, and platform quirks. Each RCA is something learned
by building.

## System Overview

| Program | What it does |
|---------|-------------|
| **newt-server** | The composed HTTP API server — the only entry point for any operational flow. Hosts three engines on one port: the **newtron engine** (loads specs, connects to SONiC devices via SSH/Redis, exposes device operations as REST endpoints — the brain), the **newtrun engine** (owns the test-run registry, executes scenarios in goroutines, streams progress over SSE), and the **newtlab engine** (deploy / destroy / status over HTTP). |
| **newtron** | CLI client. Human interface to the newtron engine — every command is an HTTP call. |
| **newtlab** | VM orchestrator CLI. Deploys QEMU virtual machines and wires them into topologies via the newtlab engine. |
| **newtlink** | Userspace bridge agent. Bridges Ethernet frames between VMs over TCP sockets. Deployed by newtlab. |
| **newtrun** | CLI client to the newtrun engine. Every command (`start`, `status`, `pause`, `stop`, `scenario`, `suite`) is an HTTP call; newt-server runs the actual scenario engine. |

**Runtime data path.** Operator commands flow from CLI through HTTP into the device:

```
┌──────────────────┐         ┌──────────────────┐
│   newtron CLI    │         │   newtrun CLI    │
└──────────────────┘         └──────────────────┘
  │                            │
  │ HTTP                       │ HTTP
  ∨                            ∨
┌──────────────────┐         ┌──────────────────┐
│   newt-server    │  HTTP   │   newt-server    │
│ (newtron engine) │ <────── │ (newtrun engine) │
└──────────────────┘         └──────────────────┘
  │
  │ SSH + Redis
  ∨
┌──────────────────┐
│     SONiC VM     │
└──────────────────┘
```

*Diagram source: [`docs/diagrams/readme-system-arch.ge`](docs/diagrams/readme-system-arch.ge).*

**Deployment side-channel.** Lab orchestration and spec loading happen out of the operational data path:

```
┌──────────────────┐
│   newtlab CLI    │
└──────────────────┘
  │
  │ deploy, wire
  ∨
┌──────────────────┐
│     SONiC VM     │
└──────────────────┘
┌──────────────────┐
│      specs       │
└──────────────────┘
  │
  │
  ∨
┌──────────────────┐
│   newt-server    │
│ (newtron engine) │
└──────────────────┘
```

*Diagram source: [`docs/diagrams/readme-deploy-sidechannel.ge`](docs/diagrams/readme-deploy-sidechannel.ge).*

Both paths converge on the same SONiC devices. **newtlab** creates QEMU VMs running SONiC and wires them with **newtlink**; the **newtron engine** (inside **newt-server**) connects to those same VMs via SSH-tunneled Redis. You can also point newt-server at hardware switches or third-party labs — **newtlab** is only needed for local virtual topologies.

## Repository Layout

```
cmd/
  newtron/          Device provisioning and verification CLI
  newtlab/          VM orchestration CLI
  newtrun/          E2E test runner CLI
  newt-server/      Composed HTTP server — hosts the newtron, newtrun,
                    and newtlab engines on one port (the only entry
                    point for any operational flow)
  newtlink/         Bridge traffic agent (deployed to remote hosts by newtlab)

pkg/
  newtron/
    *.go            Public API: Network, Node, Interface, types
    api/            HTTP server: actors, handlers, middleware
    device/sonic/   SSH tunnels, Redis DB 0/1/4/6, CONFIG_DB parsers, locking
    network/        Network type, topology graph, spec resolution
      node/         Node + Interface types, all operations, topology provisioning
    settings/       Settings resolution (flag > env > file)
    spec/           Spec types and loader
  newtlab/          QEMU, multi-host placement, socket bridges, boot patches
  newtrun/          Scenario parser, dependency ordering, step executors, reporting
  cli/              Shared CLI formatting (tables, colors, progress)
  util/             Errors, logging, IP/string helpers

networks/           Networks (1node-vs, 2node-vs, 2node-vs-service): specs +
                    their nested suites/<suite>/ directories

docs/
  newtron/          HLD, LLD, device LLD, API reference, HOWTO
  newtlab/          HLD, LLD, HOWTO
  newtrun/          HLD, LLD, HOWTO
  rca/              Root-cause analyses of SONiC platform bugs and workarounds
```

## Documentation

[Design Principles](docs/DESIGN_PRINCIPLES.md) explains the philosophy — program boundaries, object model, verification, spec-vs-config. Read it first.

| | HLD | LLD | HOWTO | API |
|-|-----|-----|-------|-----|
| **newtron** | [Architecture](docs/newtron/hld.md) | [Types & Methods](docs/newtron/lld.md) | [Usage](docs/newtron/howto.md) | [Endpoints](docs/newtron/api.md) |
| **newtlab** | [Architecture](docs/newtlab/hld.md) | [Types & Methods](docs/newtlab/lld.md) | [Usage](docs/newtlab/howto.md) | [Endpoints](docs/newtlab/api.md) |
| **newtrun** | [Architecture](docs/newtrun/hld.md) | [Types & Methods](docs/newtrun/lld.md) | [Usage](docs/newtrun/howto.md) | [Endpoints](docs/newtrun/api.md) |

Additional references: [Device Layer LLD](docs/newtron/device-lld.md) (SSH tunnels, Redis clients, CONFIG_DB types) · [RCA Index](docs/rca/) (SONiC platform analyses — frrcfgd, orchagent, SAI)

## Building

```bash
make build          # Build for current platform → bin/
make test           # Unit tests
make coverage       # Coverage report
make cross          # Cross-compile: linux/darwin × amd64/arm64
make install        # Build + install newtlink variants for remote upload
```
