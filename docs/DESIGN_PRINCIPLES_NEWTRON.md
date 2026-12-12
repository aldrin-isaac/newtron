# Design Principles

newtron is the software behind a software-driven network running on SONiC — the
open-source network operating system that runs on white-box switches
from dozens of vendors. SONiC is unusual among network operating
systems: its entire device configuration lives in a Redis database
called CONFIG_DB. Every VLAN, every BGP session, every interface
binding is a Redis hash. SONiC daemons subscribe to keyspace
notifications on these hashes and program the forwarding ASIC in
response. To configure a SONiC device is to write Redis entries in
the correct format, in the correct order, and verify that the daemons
downstream acted on them correctly. This is both SONiC's power — any
tool that can talk Redis can configure the switch — and its danger:
Redis accepts anything, validates nothing, and the consequences of a
bad write surface minutes later in a daemon log, a silent packet drop,
or an unrecoverable state. And because CONFIG_DB is just Redis,
applications can also store their own data alongside SONiC's tables —
intent records, operational metadata, anything that benefits from
living on the device itself rather than in an external store.

But the hardest problem isn't SONiC-specific. Every configuration
automation ends up keeping notes about the device somewhere between
the operator's intent and the machine — a state file, a cached model,
yesterday's parse — and notes in the middle erode: nothing forces
them to face the device before a write or after one
(`DESIGN_PRINCIPLES.md`, opening and §1). SONiC is the rare platform
where the notes can be eliminated instead of maintained, because the
device is already a database: the record of what was done can live
next to what was done, and the expected state can be recomputed from
that record on demand.

So newtron keeps no notes. The projection — what the device should
look like — is never stored: `RebuildProjection` recomputes it before
every operation, from specs and profiles on an offline Node, from the
device's NEWTRON_INTENT records on an actuated one, through the same
replay path either way. Same type, same methods, same preconditions,
same validation. The one durable record — what was applied, and why —
is written by `writeIntent` into the same ChangeSet as the CONFIG_DB
entries it explains, ahead of them, so configuration never reaches the
device without the receipt that explains it. A composite delivery
commits that set in one MULTI/EXEC (`TxPipeline`); an incremental
`Apply` writes its entries one at a time and stops on the first error —
either way the receipt leads, which is what makes a crash recoverable. That leaves the spec directory and the device as the only
two durable stores, and `execute()` runs the loop between them on
every operation — rebuild, compare, and refuse to write when device
CONFIG_DB has diverged from the projection. From this single design
decision — one object, one code path, three initializations —
delivery guarantees, offline provisioning, drift detection, and crash
recovery all follow as structural consequences rather than
independent features.

The guarantee runs to CONFIG_DB and no further. intfmgrd and vrfmgrd
can race with the database in perfect shape (RCA-037), and a
sixteen-character VRF name once left CONFIG_DB, drift, and the intent
snapshot all clean while the kernel device was never created and the
dataplane was dead (RCA-052). Below CONFIG_DB, newtron observes —
STATE_DB polls, dataplane assertions in newtrun — and does not prove.

This document explains the principles behind that architecture — not as
a reference, but as a narrative. Part I states the thesis: the Node,
the properties it produces, and the contract that keeps the system
sound as it grows. Part II establishes the domain model — how newtron
sees SONiC, how it treats device state, and where services live.
Part III describes the opinions: one pattern per primitive, consistently
enforced. Part IV defines the delivery contract — schema validation,
ordered application, post-write verification, symmetric reversal.
Part V explains what the Node records and why intent must be
self-sufficient. Part VI covers shared objects and policy lifecycles.
Part VII shows how the code reflects the model. Part VIII covers
working conventions.

Not all principles carry the same weight. Some are convictions specific
to this project — ways of thinking about the Node, device reality,
isolation, and platform relationships that shaped newtron's
architecture from the ground up. Others are established engineering
practices — single ownership, pure functions, API boundaries — that
newtron subscribes to and enforces rigorously. A few are style
preferences where reasonable alternatives exist. The summary table at
the end marks which is which.

This document also has a universal twin. `DESIGN_PRINCIPLES.md` states
each concept independently of newtron — the principle as it applies to
any automation system on an open network. This document applies those
concepts in newtron's terms: SONiC mechanics, named types, code
anchors. The two are deliberately not copies — the universal document
owns the concept and its rationale; this one owns the application. A
principle restated verbatim in both is one of them failing its job.
The mapping between them lives in exactly one place, the **Universal §**
column of the summary table at the end, and `pkg/conformance` enforces
it: adding, removing, or renumbering a principle in either document
without updating the crosswalk fails `go test`. Rows marked **—** are
newtron-implementation concerns with no universal counterpart.

One more thing. These principles were arrived at through years of
building, testing, failing, and rebuilding. The architecture, the
code, and this document itself were rewritten multiple times. Each
rewrite was not a failure of the previous version but a consequence
of learning something that could not have been learned without
building the previous version first. Each principle exists because a
previous approach failed in a way that demanded a better answer.

Read this before the HLDs and LLDs. It explains *why* things are the
way they are.

---

# Part I: The Thesis

Three principles define what newtron is and what it promises. Everything
else in this document follows from them.

## 1. The Node — Intent and Reality in One Object

A reconciler that stores its model of the device has committed to
synchronizing that model forever (`DESIGN_PRINCIPLES.md` §1). The
Node — a software object that represents a device, not the device
itself — is newtron's refusal of that commitment: it stores nothing.
It is the expected state of the device, recomputed on demand, by one
code path that starts from either end — spec files when the device
doesn't exist yet, the device's own NEWTRON_INTENT records once it
does.

The Node operates in three states — same code path, different
initialization:

- **Offline**: The projection starts empty. The same operations that
  would write to Redis instead update the projection — building
  desired state entry by entry until the full configuration is ready
  for export. The Node *is* the intent — its projection is what the
  device should look like once delivered.

- **Connected**: The Node is connected to a device but not yet
  actuated. The projection is still built from intent replay, not
  loaded from Redis. Operations write intents and render them into
  the projection. Used to apply operations and deliver them.

- **Actuated**: The Node is connected and actuated — intents loaded
  from the device's own NEWTRON_INTENT records. The projection is
  rebuilt by replaying those intents via the same code path. The
  drift guard is active: it refuses writes when device CONFIG_DB
  diverges from the projection.

Same type, same methods, same preconditions. The topology provisioner
creates an offline Node and calls the same methods the newtron CLI uses
against a connected Node:

```go
n := node.NewAbstract(specs, name, profile, resolved)
n.RegisterPort("Ethernet0", map[string]string{"admin_status": "up"})
n.SetupDevice(ctx, setupOpts)              // metadata + loopback + BGP + VTEP
iface, _ := n.GetInterface("Ethernet0")
iface.ApplyService(ctx, "transit", opts)   // VTEP precondition passes ✓
entries := n.configDB.ExportEntries()       // projection IS the accumulated state
```

The projection is not a mock — it is what makes the code path
genuinely identical. Without it, preconditions would have nothing to
check in offline mode. Applying a service needs to verify the VTEP
exists. Binding an interface to a VRF needs to verify the VRF was
created. The options without a projection are to skip the checks —
breaking the one-code-path guarantee — or to maintain a separate
tracking mechanism, which creates the second representation this design
eliminates. The projection simulates the state transitions a real device
would undergo, so preconditions in offline mode are real preconditions
— not stubs.

After every operation, the projection is updated, making each
operation's output visible to subsequent preconditions:

- Create the VRF "CUSTOMER" — projection now has `VRF|CUSTOMER`
- Bind an interface to "CUSTOMER" — precondition `VRFExists` passes
- Configure the VXLAN tunnel endpoint — projection now has `VXLAN_TUNNEL`
- Apply a service on the interface — precondition `VTEPConfigured` passes

An offline Node with all intents actuated IS a connected Node's expected
state. An actuated Node's projection — rebuilt from NEWTRON_INTENT
records — IS what an offline Node would produce from the same specs and
profile. The three states are not analogous — they are literally the
same computation, differing only in where the intents come from and
where the projection goes.

This is the thesis. Delivery guarantees, offline provisioning, drift
detection, intent recording — all follow from a system where intent and
reality share a type, a code path, and a set of invariants.

### Provisioning vs operations

Three states of the same object yield two modes of use — not as separate
systems, but as different initializations of the same computation.
Day-0 — deploying hardware, imaging the OS, wiring the topology — is
outside newtron's scope (newtlab handles it). newtron's world begins
at Day-1.

**Provisioning** — Day-1, build provisioning — is the one operation
where intent replaces reality entirely. An offline Node builds the
complete desired state — every VLAN, every VRF,
every BGP session, every service binding — by running the same methods
in the same order that an operator would run interactively. The
projection is exported via `ExportEntries()` and delivered via
`Reconcile()` — overwriting whatever the device had before. This is
the only path where newtron asserts authority over device state.

**Operations** — Day-2 in industry parlance — are mutations against
the projection. Before every operation, `RebuildProjection()` re-derives
the projection from the latest intents — ensuring each operation sees
fresh, authoritative state. Preconditions check the projection, not raw
device CONFIG_DB. In actuated mode, the drift guard also fires: if
device CONFIG_DB diverges from the projection, the operation is refused
until the operator reconciles. Drift detection (§21) answers the
divergence question when asked; `Reconcile()` delivers the projection
to fix it.

The same methods run in both cases. The same preconditions fire. The
same schema validation catches invalid entries. Only initialization and
output differ: offline Nodes start empty and build up the projection for
later export; actuated Nodes replay NEWTRON_INTENT records to rebuild
the projection and apply changes through it. This is not a convenience — it is the guarantee. A feature
added to one mode is immediately available in the other, because there
is no other. A bug fixed in one mode is fixed in both, because there
is only one code path to fix.

---

## 2. Three Properties of One Code Path

Universal §2 owns the concept: delivery guarantees, offline
provisioning, and drift detection are structural consequences of the
one code path, not independently built features.

In newtron the three land on concrete mechanisms:

- **Delivery guarantees** — the ChangeSet that previews an operation is
  the object that executes it (§11), so there is no re-derivation to
  diverge.
- **Offline provisioning** — the topology provisioner calls the same
  operation methods on an offline Node (§12), so a service type that
  works interactively works in full-device provisioning the same day,
  validated by the same preconditions.
- **Drift detection** — the expected state is an offline Node rebuilt
  from the device's own NEWTRON_INTENT records: replay the intents, read
  actual CONFIG_DB, and the diff is the drift (§21). No journal, no state
  file, no separate reconciliation engine.

---

## 3. The Enforcement Contract

Universal §3 owns the concept: per-feature reliability doesn't scale, so
reliability is made a property of the pipeline, not of each primitive
that passes through it.

In newtron the pipeline is the Node's `op()` method — preconditions,
schema validation, ChangeSet production, projection update, intent
recording — and every mutating operation flows through it. Because all
three Node states share that one pipeline (§1), a guarantee proven in
one holds in all; the pipeline is not an aspiration above the code, it
is the code. The four delivery guarantees (schema validation, ordered
application, post-write verification, symmetric reversal; §10, machinery
in §11–§18) are properties of the pipeline: a new primitive inherits
them with no new code, an existing one keeps them when it changes. The
primitives are the variable; the contract is the invariant — which is
how newtron accumulates capability without accumulating fragility, and
why it is never done, always acquiring primitives rather than converging
on a final set.

---

# Part II: The Domain Model

The Node mediates between intent and reality — but what does reality
look like, and where does intent come from? These five principles
establish the domain model: SONiC as a database, specs as intent,
CONFIG_DB as reality, the interface as the point of service, and the
scope boundaries that keep each tool's failure domain contained.

## 4. SONiC Is a Database — Treat It as One

Every layer of indirection between a tool and the system it manages is
a layer where information is lost. SONiC CLI output is a rendered view — it
shows what the developer chose to show, formatted how they chose to
format it, with errors they chose to surface. The database is the data
itself.

SONiC's architecture is a set of Redis databases — CONFIG_DB (desired
state), APP_DB (computed routes from FRR), ASIC_DB (SAI forwarding
objects), STATE_DB (operational telemetry) — with daemons that react to
table changes. This is not an implementation detail; it is the
architecture. The databases are the source of truth for what the device
is doing. The daemons are reactive processors that transform one
database's state into another's.

newtron interacts with SONiC exclusively through Redis — because Redis
*is* the data, not a description of it. CONFIG_DB writes
go through a native Go Redis client over an SSH-tunneled connection —
not through SONiC's `config` CLI commands. Route verification reads APP_DB
directly. ASIC programming checks traverse ASIC_DB's SAI object chain.
Health checks read STATE_DB.

The alternative — SSHing in and parsing SONiC CLI output — is fragile in ways
that compound silently. `show ip route` output varies between SONiC
releases; a tool that parses it must be patched for every release.
`config vlan add` returns exit code 0 even when it silently fails; a
tool that trusts the exit code believes the VLAN was created when it
wasn't. Text parsing adds a translation layer between what the device
knows and what the tool sees — and every translation layer is a place
where meaning can be lost, reformatted, or silently dropped. Redis
eliminates that layer: the data structures *are* the interface. A hash
in CONFIG_DB is the configuration, not a description of it.

When Redis cannot express an operation (persisting config to disk,
restarting daemons, reading platform files), device shell commands are
used as documented exceptions — each tagged `CLI-WORKAROUND` with a
note on what upstream change would eliminate the workaround. The goal
is to reduce these over time, not normalize them. Every shell call in the
codebase is either an inherent exception (the operation requires the
filesystem) or a temporary workaround (Redis could provide this but
doesn't yet). There is no third category.

---

## 5. Specs Are Intent; The Intent DB Is Authority

Terraform owns its state file. Kubernetes owns its etcd. They can be
reconcilers because they are the sole writer — if state drifts, it
drifted from *their* truth, and they can push it back. The sanest
architecture for any system that writes device state is a single owner.

newtron IS that owner. It writes NEWTRON_INTENT records to CONFIG_DB
alongside the entries those intents describe. The intent DB is the
primary state — the projection (expected CONFIG_DB) is derived from it.
External CONFIG_DB edits are drift, detected by the drift guard and
refused until the operator reconciles. Detection is scoped to the tables
newtron writes (`DiffConfigDB` compares only `ownedTables`, skips `PORT`
and `DEVICE_METADATA`, and — because the field check is a subset — does not today catch an
unexpected extra field added to an owned row, a known limit given such a
ghost field can mislead a daemon, §11). newtron does not support
brownfield — two opinionated architectures cannot converge on the same
device; the scoping shares one CONFIG_DB with the platform's
boot-established tables, it is not licence to co-manage the ones newtron
owns.

The paired framing that follows from this governs every operation:

**Specs** define what services, policies, and overlays are available.
They are the vocabulary of the network — "a service called transit
has eBGP peering with an ingress filter" — describing *how* each
primitive should behave, not *where* it should be applied. Which
interface gets which service is the operator's decision, made at
apply time via newtron's CLI or HTTP API. Specs can live in
version-controlled JSON files, or be pushed to newtron at runtime by
an external system (a CMDB, a provisioning portal) via its API.
newtron does not mandate where specs come from — only that they are
loaded into its running state before an operation references them.

**CONFIG_DB** is what exists on the device, whether correct or not. It
is imperative — "VRF|Vrf-customer-Ethernet0 exists with vni=3001." It
uses concrete values: IPs, VLAN IDs, AS numbers. It lives in Redis on
each device and is produced at apply time — though admins and other
tools can and do edit it directly.

The translation from spec to CONFIG_DB entries uses device context to
derive concrete values. Each device has a **profile** — its identity in
the network: AS number, loopback IP, EVPN peers, platform type. When
a service spec says `"peer_as": "request"`, that means the AS number
is supplied by the operator at apply time (via `--peer-as` on the newtron CLI,
or from a topology file during provisioning). A filter reference says
`"ingress_filter": "customer-in"` — newtron expands this into numbered
ACL rules from the filter definition.

This separation enables two properties that matter:

1. **The same spec applied to different devices produces different
   config** — because the concrete values come from each device's
   context, not from the spec itself.

2. **The same spec applied twice to the same device produces identical
   config** — because the translation is deterministic. This is what
   makes reconciliation idempotent.

### After application, the intent DB is the authority

Once intents are written, the intent DB (NEWTRON_INTENT records on the
device) is the primary state. The projection — the expected CONFIG_DB
— is derived by replaying those intents. External CONFIG_DB edits are
drift from what the device's own intents declare, not a new "reality"
that newtron accepts. The drift guard detects the divergence and
refuses writes until the operator reconciles.

There is no background reconciliation loop — but newtron is not
passive either. Every operation begins with `RebuildProjection()`,
which re-derives expected state from the latest intents. If the
projection and device CONFIG_DB disagree, the drift guard fires. The
operator must either reconcile (overwrite the device to match intent)
or clear intents and start fresh.

Different operation types interact with this model differently:

- **Provisioning** is the initial act of establishing device state from
  intent. An offline Node builds the complete projection, then
  `Reconcile()` delivers it to CONFIG_DB — removing stale keys while
  preserving factory defaults (MAC, platform metadata, port config).

- **Basic operations** (CreateVLAN, ConfigureBGP) read CONFIG_DB to check
  preconditions — "does this VLAN already exist?" — but generate entries
  from specs and profile, not from device state.

- **Service operations** trust the intent record as ground reality.
  `ApplyService` reads CONFIG_DB for idempotency filtering on shared
  infrastructure (does the VLAN or VRF already exist?). `RemoveService`
  reads the NEWTRON_INTENT record — not CONFIG_DB tables, not
  specs — to determine what to tear down.

### Intent records are ground reality for teardown

NEWTRON_INTENT records live on the device, not in spec files.
When an operation is applied to a resource, newtron writes an intent
record to CONFIG_DB that captures exactly what was applied — which
VLANs, VRFs, ACLs, and VNIs were created for that operation.

The intent record is the sole input for teardown. `RemoveService` does not
re-derive the removal from the spec, because the spec may have changed
between apply and remove. What matters is what was *actually applied*.
For example, EVPN overlay parameters (L3 VNI, its transit VLAN) are
stored in the intent record so removal can tear down overlay infrastructure
without looking up the VPN spec — which may have changed since the
service was applied.

When adding a new forward operation that creates infrastructure, the
question to ask is: *can the reverse operation find everything it needs
in the intent record alone?* If not, the intent record is incomplete.

### Why newtron is not a reconciler — and why it is a superset of one

A reconciler runs a continuous loop: read desired state, read actual
state, compute delta, apply delta. Terraform's `plan` + `apply` is
the manual version of this loop. Kubernetes controllers are the
automated version. Both require a single canonical source of desired
state to diff the device against.

newtron does not run a reconciliation loop — but it has every
capability a reconciler has. Reconstruction (§21) produces expected
state from specs and intent records. Drift detection (§2) diffs
expected against actual. `Reconcile()` (§21) delivers the fix through
the same pipeline that created the state. This is Terraform's
`plan` + `apply` cycle, using the same code path that provisions
and operates the device.

What newtron adds beyond a reconciler:

- **Incremental operations with domain-aware reversal.** Terraform
  diffs full state. newtron also has operation-level primitives
  (`ApplyService` / `RemoveService`) with intent-tracked reversal —
  forward and reverse are symmetric domain operations (§15), not
  mechanical state diffs.

- **Crash recovery.** Terraform's state file can diverge from reality
  after a crash — `terraform import` and manual state surgery are the
  recovery paths. newtron's intent records live on the device. The
  drift guard detects incomplete operations (projection ≠ device
  CONFIG_DB). `Reconcile()` is the recovery path — no external state
  surgery needed.

- **On-device state.** Terraform stores state in a file or remote
  backend, separate from the target. newtron's intent records live on
  the device. No external state to lose, corrupt, or diverge.

- **Same code path connected and offline.** Terraform's plan runs against
  provider APIs. newtron's offline Node runs the same methods
  that run on connected Nodes — the projection IS the plan, generated by
  the same code that executes incremental operations.

For incremental operations, the desired state is the projection —
derived from intent replay and updated by each operation. newtron does
not run a continuous reconciliation loop, but it has full
reconciliation capabilities. It uses them on demand (drift detection,
`Reconcile()`), not continuously.

Two opinionated architectures cannot converge on the same device.
newtron's device-reality checks minimize harm — they don't accommodate
existing config from a different architectural model.

**The intent DB is the primary state; the projection is its CONFIG_DB
expression; the device is where the projection is delivered.
Reconciliation is available; continuous reconciliation is not the
operating mode.**

### Baseline prerequisites are non-negotiable

newtron tolerates writers it cannot see — those touching tables it
doesn't own (§5 scoping) — but it requires a device baseline it will not
share.
SONiC supports two modes for BGP configuration: unified mode, where
CONFIG_DB entries flow through SONiC daemons to FRR, and split mode,
where vtysh configures FRR directly. newtron is Redis-first (§4). It
writes BGP configuration to CONFIG_DB and depends on daemons to relay
those entries. Split mode breaks this path — vtysh bypasses CONFIG_DB
entirely.

Unified mode is non-negotiable. This is the one place where coexistence
of two configuration approaches is refused. `newtron init` establishes
the baseline: unified mode enabled, factory artifacts cleaned,
platform-specific patches applied. After init, a writer touching
tables newtron doesn't own is outside the drift guard's view — tolerated
because invisible, not accommodated as a feature (§5); an edit to an
owned table is drift. It refuses a writer that changes the baseline
itself.

Other baseline requirements may emerge as new primitives require them.
The principle is the same: state the prerequisites, establish them once
at initialization, and leave untouched only what it does not own.

---

## 6. The Interface Is the Point of Service

Universal §6 owns the concept: whatever you bind services to becomes
your unit of lifecycle, state, and isolation, and binding to the
interface makes each port independently manageable — one binding, one
lifecycle, one blast radius. In newtron that unit is `Interface`, and
the rest of this section is where the abstraction meets SONiC.

Container membership is the one boundary on this isolation (universal
§6). A PortChannel member cedes its L2/L3 configuration to the LAG —
configuring a member (`ConfigureInterface`, `SetProperty`) is refused;
the PortChannel is configured instead. A member of a serviced VLAN cedes its
service-derived policy rows to the VLAN's IRB binding: those rows are
derived from the binding and the membership, owned by the IRB service
and bound from it, not carried by the port
(`irb-service-redesign.md`). Services on two unrelated interfaces stay
independent; two members of one serviced VLAN share exactly the
container-scoped policy and nothing else. Which surface each interface
kind cedes is declared in the capability model (`interface_kind.go`).

Because the interface is the unit of service in the domain, it is the
unit of service in the code. `ApplyService` lives on Interface — not
on Node, not on Network — because the interface is the entity being
configured, the point where a service becomes real. `cs.Verify(n)`
lives on ChangeSet (passing the Node for its Redis connection).
`GetService` lives on Network because services are network-wide
definitions independent of any device.

```
┌────────────────────────────────────────────────┐
│                                                │
│                    Network                     │
│                  owns: specs                   │
│      GetService(), GetFilter(), GetZone()      │
│                                                │
└────────────────────────────────────────────────┘
  │
  │ parent ref
  │ (SpecProvider)
  ▼
┌────────────────────────────────────────────────┐
│                                                │
│                      Node                      │
│ owns: profile, resolved specs, Redis, ConfigDB │
│    SetupDevice(), CreateVLAN(), CreateVRF()    │
│                                                │
└────────────────────────────────────────────────┘
  │
  │ parent ref
  ▼
┌────────────────────────────────────────────────┐
│                                                │
│                   Interface                    │
│ owns: interface identity (name + parent node)  │
│   ApplyService(), RemoveService(), BindQoS()   │
│  ConfigureInterface(), BindACL(), UnbindACL()  │
│                                                │
└────────────────────────────────────────────────┘
```

The general principle: **a method belongs to the smallest object that
has all the context to execute it.** When `Interface.ApplyService()` is
called, the interface reaches up to the Node for the AS number, up to
the Network for the service spec, and combines them
with its own identity to produce CONFIG_DB entries. No external
function orchestrates this — the object has everything it needs through
its parent chain.

Interface delegates to Node for infrastructure (Redis connections,
CONFIG_DB cache, specs) just as a VLAN interface on a real switch
delegates to the forwarding ASIC for packet processing. The delegation
does not make Interface a forwarding layer — it makes Interface a
logical point of attachment that the underlying infrastructure services.

Whatever can be right-shifted to the interface level, should be. BGP
is the clearest example. eBGP neighbors are interface-specific — they
derive from the interface's IP and the service's peer AS, so they
belong to interface configuration via `ApplyService`. Overlay peering
is device-specific — it derives from the device's role, so it belongs
to device-level setup. The rule is the same as for methods: push
configuration down to the most specific entity that fully determines
it. Interface-level config is more composable, more independently
testable, and easier to reason about than device-level config that
happens to mention an interface.

---

## 7. Definition Is Network-Scoped; Execution Is Device-Scoped

The "transit" service defines what eBGP peering looks like — peer
group, route policy, filter references. It says nothing about which
interface, which switch, which AS number, or which loopback IP. When
an operator applies it to Ethernet0 on switch1, the device context
turns that abstract definition into concrete CONFIG_DB entries. The
definition belongs to the network; the binding belongs to the operator.

This is not organizational tidiness. It determines whether two
lifecycles — defining what services exist and executing them on
devices — can evolve independently. A service defined inline on each
device means that changing the service means changing every device. A
device that can't be configured until every service it might use is
defined means the device lifecycle is held hostage by the definition
lifecycle. Both directions of coupling are unnecessary if definition
lives at the network level and execution at the device level.

A service can be defined before any device connects. A device can
consume a service defined after it connected. Neither layer should
require the other to be in a particular state for its own operations
to succeed.

### Hierarchical spec resolution

Seven spec maps — Services, Filters, IPVPNs, MACVPNs, QoSPolicies,
RoutePolicies, and PrefixLists — are defined in a three-level
hierarchy: network → zone → node (node spec). **Lower level
wins.** A service defined at the node level overrides the same-named
service at the zone level, which overrides the network level.

The architect defines standard templates at the network level —
available to every device. A zone ("datacenter-east") can specialize.
An individual device can override further. You never copy-paste a full
spec at every level; you only define what differs.

The device **SSH login** (`ssh_user` / `ssh_pass`) resolves the same
way — a scalar rather than a map (`SSHCredentials`, embedded alongside
the seven maps). A login is usually uniform across a network, so it is
set once at network scope and overridden only where a zone or node
differs; it then falls back to the platform's default `Credentials`.
Same principle — define once, override the exceptions.

**Platforms are global-only.** Platform definitions describe hardware
capabilities — HWSKU, port count, NIC driver — not network intent.
They have no meaningful per-zone or per-node variation.

Each node resolves its view of the specs — the merged spec maps, its own
node spec, and the values resolved from them (ASN, loopback, SSH login,
EVPN neighbors). This separates **what specs exist** (the three-level
hierarchy) from **what specs does this device see** (the node's view).
Operation code calls `GetService(name)` on the node and receives the
definition that wins for that device; zones and overrides are invisible
to it.

### A node's view is resolved per operation

A node never keeps its view between operations. `RebuildProjection`, which
runs before every operation, resolves the view afresh through
`Network.ResolveNodeSpecs` before it replays a single intent, and the
operation uses that one view until it ends. The node's two inputs — its
intents and its specs — are re-derived at the same moment, by the same rule.

Resolving the view once, when the node is built, is the same thing only
while a node lives for one operation — true of a process that runs one
command and exits, false of a server whose nodes outlive many. Kept
any longer, the view answers from definitions the network has replaced.
A QoS policy deleted and re-created with four queues is bound with the two
the kept view still holds; an `update-service`, a zone or node override, a
rotated secret are missed the same way. Drift stays clean, because the node
rebuilds its expectations from the same stale view, and the gap closes only
when the node itself is replaced — after the actor's idle timeout or a
server restart — with nothing to tie the change in behavior to the spec
write behind it. A lookup that falls through to the network on a miss
cannot repair this: it reaches new names, and a replaced definition is
never a miss.

Holding a view still for one operation is the other half, and it rests on
the writers: **nothing a view can reach is ever edited in place.** Every
write to the specs a node resolves — the spec maps, the SSH logins, zone and
node specs — edits a private copy and publishes it whole once it is on disk.
Zone and node writes get their copy by re-reading their file
(`Loader.MutateZoneSpec`, `Loader.MutateNodeSpec`); network-scope writes
copy the spec maps (`withWriteTarget`) or the SSH login (`withSSHTarget`).
From the topology a view reads only which devices it holds, and every write
that changes that swaps in an edited copy (`applyTopology`); saving a
device's intents edits its steps in place (`SaveDeviceIntents`), which no
view reads. A view therefore
points only at definitions that will not change under it — and a refused
or failed write leaves the specs exactly as they were, in memory as on
disk. The view is taken under the same read locks the writers take, so no
write lands halfway through it.

Resolving a view merges the spec maps and reads the cached node and zone
specs — small next to the projection rebuild that already runs at the same
point (§35).

### Authoring overrides: the network-floor invariant

Resolution above is the read side. The write side lets an operator
*author* an override at a zone or node through the same API that authors
network specs: `create-`/`update-`/`delete-` (and the sub-rule verbs)
carry an optional `scope` + `scope_instance`. Absent scope means network,
so the surface is **flat at the boundary** (one form, two discriminators)
while storage stays **hierarchical underneath**. The schema declares the
two discriminators — `scope` as an enum, `scope_instance` as a
scope-conditional reference — so a schema-driven UI renders the override
form with no special-casing.

Scoped writes hold to one invariant: **a resource may exist at zone or
node scope only if it also exists at network scope.** An override is a
*refinement of an existing base*, never a new name introduced at a leaf.
This is what keeps resolution total — every device's chain bottoms
out at the network definition, so a reference can never dangle from any
device's perspective, no matter which of hundreds resolves it.

The invariant decides the whole integrity story, and keeps it small:

- **Forward reference checks stay at network scope, unchanged (§13).**
  Because every referenceable name exists at network, a reference resolves
  iff it resolves at network — the check never becomes scope-relative.
- **Deleting an override is always safe** — consumers fall back to the base
  the invariant guarantees still exists.
- **Deleting the network base is guarded** — refused while anything
  references it at *any* scope, or while any override still sits below it
  (remove the overrides first; deletion is bottom-up, §15).
- **Deleting a scope container** (a zone, a node profile) that still holds
  overrides is refused for the same reason — it would silently remove
  authored resources.

The alternative — letting an override introduce a name with no base — was
rejected: it makes "is this reference satisfied?" a per-device question
(resolved where the name happens to be defined below, dangling elsewhere),
which is both expensive to check and impossible to distinguish from a
typo. The floor invariant trades a small authoring discipline — define the
base first — for resolution that is total by construction.

**Define once at the broadest applicable scope; override only where
necessary; resolve afresh at the start of every operation, never keep the
view. An override always rests on a network-level base.**

---

## 8. Scope Boundaries — What newtron Owns

A tool that deploys infrastructure *and* configures devices *and*
orchestrates multi-device workflows has three jobs — and a refactor to
any one of them can break the other two. The blast radius of a change
is the entire tool, because the abstraction levels are entangled inside
a single process. This is the default architecture of most automation
systems, and it is the reason most automation systems are fragile.

newtron operates per-device — one scope, one failure domain. Each operation targets one device, translating specs
into CONFIG_DB entries through an SSH-tunneled Redis connection. newtron
never talks to two devices at once. Multi-device coordination is not
its job.

newtron is a client-server system. The newtron engine (inside `bin/newt-server`)
loads specs, maintains device connections, and exposes all operations
as an HTTP API. The newtron CLI is one thin client; orchestrators are
another kind of client. Multi-device coordination — deciding what to
apply, where, in what order — belongs to orchestrators that consume
the same API.
newtrun, the project's E2E test orchestrator, is one: it provisions
devices through newtron, then asserts correctness across the fabric.
newtron's observation primitives (`GetRoute`, `RunHealthChecks`)
return structured data, not judgments (§14), so any orchestrator can
make its own decisions.

Good automation development requires a virtual twin — the ability to
stand up a faithful replica of the target network running real SONiC
software and exercise every primitive against it. Without this, you
are testing against documentation, not behavior (§38). newtlab
provides this: QEMU VMs wired into topologies that newtron configures.
The virtual twin is separate infrastructure — it validates the
automation, it is not the automation.

### Integration through owned data, reached by API

Each kind of data has exactly one owning engine (§27), and an engine
that needs data it does not own asks the owner over HTTP — it does not
open the owner's files or spawn its binary. newtron owns the spec
directory; newtlab owns lab runtime state. newtlab reads specs through
newtron's HTTP client (the `NewtronClient` interface in
`pkg/newtlab/newtlab.go`, "never by spawning its binary"), and newtron
resolves a device's SSH port from newtlab at `Device.Connect` time
(`network.go`: "SSH port is resolved from newtlab … not from the
spec") — neither engine reads connectivity out of the other's files.

- Spec data (network, nodes, zones, services) is newtron's; other
  engines read it through `/newtron/v1/...`, by name.
- A device's runtime SSH port is a lab allocation, resolved from newtlab
  at connect. Its management address, for real hardware, is the node
  spec's own `mgmt_ip` — newtron's owned data, not a copy pulled in from
  elsewhere.
- Orchestrators invoke newtron's API, passing spec references by name.

This means no shared libraries (a change to internal types rebuilds
nothing else) and one writer per kind of data (§27). Each engine is a
separate binary with a separate failure domain; integration is by API,
so the owning engine must be reachable when its data is needed.

---

# Part III: The Opinions

A Node without opinions is a general-purpose Redis writer — capable of
anything, guaranteeing nothing about consistency across primitives.
These two principles define what the Node enforces: one pattern per
primitive, and a delivery pipeline that makes every pattern stick.

## 9. The Opinion Is in the Pattern

The Node enforces opinions — but not at the level most opinionated
tools choose. It does not prescribe a topology. It prescribes the
bricks.

Every piece of SONiC configuration — a VLAN, a BGP session, a service
binding, an ACL rule — can be configured many ways in CONFIG_DB. An
operator choosing between them isn't making a topology decision. They're
making a *primitive* decision — how this one unit of configuration should
look on the device. newtron makes that decision once, for every
primitive, and gives the operator everything else back.

The opinions live at the smallest possible level — the individual
CONFIG_DB entry pattern — not at the network level. newtron does not
prescribe a network topology. It does not tell you how many spines to
deploy or where to place your overlays. It prescribes how each unit of
configuration should look. What you build from those units — the
topology, the overlays, the scale — is your design.

This produces two distinct layers of architecture:

- **Configuration architecture** — one pattern per primitive. How a VLAN
  is structured, how a BGP neighbor is established, how a service binds
  to an interface. These patterns can evolve — all-eBGP today, new
  routing models tomorrow — but at any point in time, each primitive has
  exactly one pattern.

- **Topology architecture** — the operator's composition. Spine-leaf,
  hub-spoke, single overlay, multiple overlays, two nodes or two hundred.
  newtron constrains the building blocks, not the building.

Consistent primitives compose into a coherent network. This is not a
hope — it is a structural consequence. When every VLAN follows the same
pattern, every BGP session the same model, every service binding the
same lifecycle, the pieces fit together because they were shaped by the
same hand. Coherence is not imposed from above; it emerges from below.

---

## 10. Delivery Over Generation

Universal §10 owns the concept: generation is the solved part;
delivery — validate, apply, verify, reverse — is the hard part, and its
guarantees are structural properties of the pipeline (§3), not
after-the-fact additions. Without them configuration erodes — partial
applies orphan entries, overlapping writes munge shared state, blind
teardown corrupts what it cannot distinguish. In newtron the pipeline
answers each directly:

1. **Validated against schema.** Every CONFIG_DB entry passes YANG-derived
   constraint checking before reaching the device. A typo in a field name
   is caught at the point of write, not when a daemon silently ignores
   the entry thirty seconds later.

2. **Applied as one ordered set.** Every mutating operation produces a
   ChangeSet — a complete, ordered description of what will change —
   computed fully before any Redis write occurs. Dry-run is the default;
   execution is opt-in. The intent record leads the set. A composite
   delivery commits the whole set in one Redis MULTI/EXEC (`TxPipeline`);
   an incremental `ChangeSet.Apply` writes its entries in order via
   per-entry `SetWithReply`/`DeleteWithReply`, stops at the first
   failure, and records in `DeviceOps` exactly what landed. Neither
   promises the daemons consuming those entries acted on them — that is
   verification's job, not application's.

3. **Verified by re-reading.** After execution, newtron re-reads every
   entry it wrote and diffs against the ChangeSet. If anything is missing
   or different, you know immediately — not when a health check fails an
   hour later.

4. **Reversible by construction.** Every forward operation records what
   it did — on the device, as an intent record. Teardown reconstructs
   from what was actually applied, not from current device state that may
   have changed since. No guessing, no scanning, no "does this entry
   belong to me?"

These guarantees are properties of the pipeline, not of any specific
primitive. Every new primitive inherits them without new code.
When an existing primitive changes, they remain. The pipeline absorbs
growth; individual primitives do not need to earn their own reliability.

---

# Part IV: The Delivery Contract

Opinions and delivery guarantees are promises. Promises without
machinery are aspirations. These eight principles describe the concrete
mechanisms — the ChangeSet that makes every operation previewable,
executable, and verifiable; the validation that prevents bad writes
from reaching the device; the symmetric operations that ensure
nothing newtron creates becomes permanent debris; the verb vocabulary
that encodes lifecycle contracts in operation names; the granularity
rule that defines coherent operation boundaries; and the write
ordering that respects SONiC's invisible dependency graph.

## 11. The ChangeSet Is the Universal Contract

Most systems preview changes with one mechanism, execute them with
another, and verify them with a third. The three mechanisms are built
at different times, by different developers, for different purposes —
and they inevitably diverge. Preview says the operation will create
five entries; execution creates six. Execution succeeds; verification
checks a different set of fields than execution wrote. These are not
exotic bugs. They are the natural consequence of maintaining three
separate representations of "what this operation does."

The ChangeSet collapses all three into one object. Every mutating
operation produces a ChangeSet — an ordered list of CONFIG_DB mutations
with table, key, operation type, old value, and new value:

1. **Dry-run preview** — display what would change before anything is
   written. The ChangeSet *is* the preview.
2. **Execution receipt** — the same ChangeSet drives the Redis writes.
   What was previewed is what gets written.
3. **Verification contract** — `cs.Verify(n)` re-reads CONFIG_DB and
   diffs against the same ChangeSet. What was written is what gets
   verified.

The three representations cannot diverge because they are one
representation. Creating a VLAN produces a ChangeSet with one entry.
Applying a service produces a ChangeSet with a dozen. Composite
delivery uses a different write path but the same verification:
re-read every entry from CONFIG_DB, diff against what was expected.
The verification doesn't know or care what produced the entries —
ChangeSet or composite, one entry or hundreds. Any operation that
writes CONFIG_DB entries is automatically previewable, executable,
and verifiable. Adding a new operation never requires adding a new
verification method.

A ChangeSet is the unit of a single newtron invocation — computed whole
before any write, and the boundary at which reversal is defined. If an
orchestrator makes multiple invocations and the second fails, deciding
whether to roll back the first is the orchestrator's responsibility.
newtron provides the mechanism (each ChangeSet can be reversed through
domain operations); the orchestrator decides the policy.

### Replace semantics: teardown-replace uses DEL+HSET

Redis `HSET` merges fields into an existing hash — it does not remove
old fields. A **teardown-replace** (`RefreshService`, re-provisioning)
therefore `DEL`s the key first, then `HSET`s the new fields: without the
`DEL`, stale fields persist as ghost data — a service binding that drops
`qos_policy=gold` keeps the field under a bare `HSET` — and the daemon
never sees the removal it needs to clean up its internal state. Apply
preserves the delete+add order; verification checks final state only (a
key deleted then re-added is verified as "should exist with new fields").

That is teardown, not editing. An **in-place update** (`update-X`) is the
opposite intent — it keeps the key present and is delivered as a field
diff, never a `DEL`+`ADD` of the same key (§48).

---

## 12. Dry-Run as First-Class Mode

Universal §12 owns the concept: dry-run is the default and execution is
opt-in, and the forced separation of computation from execution is the
same constraint that makes offline provisioning possible.

In newtron the execute flag is `-x` — absent, an operation previews its
ChangeSet and returns. The separation is structural: an operation
resolves its whole ChangeSet (every table, key, and field) before any
Redis write, so preview has a place to stop. Offline provisioning falls
out of the same constraint — the offline Node (`NewAbstract`, §1) runs
the same operations against the projection with no transport, and
`ExportEntries` yields the finished configuration for delivery later.

---

## 13. Prevent Bad Writes, Don't Just Detect Them

Catching bad writes after they land is too late. The SONiC daemon
that ingests an invalid entry may crash, silently corrupt state, or
enter an unrecoverable mode before any post-write check can run. The
debugging session that follows works backward from effects
("orchagent is restarting") to causes ("a VLAN ID was out of
range"), a process that can take hours and provides no guarantee of
finding the root cause.

The only reliable solution is to prevent the write from reaching the
device at all. newtron does this at two distinct levels — one for
business logic, one for data format — and both must pass before a
single byte reaches Redis:

### Preconditions enforce business logic

Every mutating operation runs precondition validation before the
ChangeSet is even generated:

```go
n.precondition("apply-service", ifName).
    RequireInterfaceExists(ifName).
    RequireInterfaceNotLAGMember(ifName).
    RequireNoExistingService(ifName).
    RequireVTEPExists().  // if EVPN service
    Result()
```

Preconditions are built into the operation, not bolted on by the caller.
You cannot call `ApplyService` and skip the checks — they run as the
first step of the operation. This is application-level referential
integrity for a database that has none.

For removal operations, newtron consults the intent records to determine
whether shared resources (VRFs, VLANs, ACLs) are still referenced by
other service bindings before deleting them. A VRF used by three interfaces isn't
removed until the last interface unbinds from it.

### Schema validation enforces data format

Every ChangeSet passes through validation before any Redis write.
newtron maintains an internal schema derived from SONiC YANG models
that checks types, ranges, enums, and patterns for every table and
field:

```go
func (cs *ChangeSet) Apply(n *Node) error {
    // ... precondition checks (business logic) ...
    if err := cs.Validate(); err != nil {
        return err  // schema violations → no writes at all
    }
    // ... Redis writes ...
}
```

The schema is **fail-closed**. Unknown table → error. Unknown field →
error. Every table newtron writes must have a schema entry. Adding a
write to a new CONFIG_DB table without declaring its schema produces a
validation failure — catching misspelled field names at the point of
write, not when a SONiC daemon silently ignores the entry thirty
seconds later.

**YANG is the authority** for value constraints. Ranges, enums, and
patterns in newtron's schema must match the SONiC YANG model. When
they diverge, the deviation is documented with an explanation.

**Preconditions and schema validation together make the invalid states
unrepresentable at the API level.** The operator who passes a bad value
gets an immediate, specific error — not a daemon crash thirty seconds
later.

### Two kinds of refusal — and they are not the same

Pre-operation checks refuse work for two fundamentally different
reasons. The first: "the resource you're targeting doesn't exist." The
VLAN isn't in CONFIG_DB. The interface isn't on the device. The VRF was
never created. This is a `PreconditionError` — the operation's subject
is absent.

The second: "the resource exists but can't be safely modified." The
VRF has interfaces still bound to it. The IP-VPN has service bindings
that reference it. The operation's subject is present, but acting on
it would damage other consumers. This is a `ConflictError` that names
those consumers — the same type a spec delete refused for its references
returns.

The two must return different error types because callers respond to
them differently. During normal interactive use, both are errors — the
operator sees a message and adjusts. But during automated recovery
(rolling back a crashed operation), "doesn't exist" means the forward
operation never created the resource — skip it, nothing to undo. "Has
active consumers" means something the recovery path didn't expect —
stop and let the operator investigate.

Every "resource not found" check — whether in the `PreconditionChecker`
(`RequireVLANExists`), a lookup method (`GetInterface`), or an inline
existence check — must return a precondition failure: `PreconditionError`,
or, from a lookup by name, the `NotFoundError` that unwraps to the same
sentinel and lets a read of an absent resource answer 404. Both kinds of
refusal answer 409 to a write; the type, not the status, tells them apart.
This is not a style choice. Any code path that needs to distinguish
"missing" from "conflicting" depends on the error type to make that
distinction. A
lookup that returns `fmt.Errorf("not found")` is indistinguishable from
a lookup that returns `fmt.Errorf("still in use")` — and a recovery
path that cannot tell them apart must treat both as fatal, losing the
ability to gracefully skip missing resources.

---

## 14. Verify Your Writes; Observe Everything Else

A tool that writes CONFIG_DB entries and a tool that checks whether
routes propagated across a fabric are doing fundamentally different
things — even though both are "verification." The first is checking its
own work against a known contract. The second is interpreting a
distributed system's emergent behavior. Conflating them — building a
tool that both writes config and asserts cross-device correctness —
forces the tool to encode assumptions about the entire network. Those
assumptions break the moment the network changes in a way the tool
didn't anticipate.

newtron draws the line at what it can *know* versus what it can only
*see*.

**Assertions** check newtron's own work. `cs.Verify(n)` re-reads
every CONFIG_DB entry newtron just wrote and diffs against the
ChangeSet. If anything is missing or different, it's a bug in newtron
or a device anomaly. There is exactly one assertion primitive — because
there is exactly one write mechanism (the ChangeSet). This assertion
is absolute: newtron knows what it wrote, so it can verify with
certainty.

**Observations** return device state as structured data. `GetRoute`
returns a route entry (or nil). `GetRouteASIC` returns a resolved SAI
chain. `RunHealthChecks` returns a health report. These methods don't
know what the "correct" answer is — they report what they see and let
the caller decide what it means.

The reason observations cannot be assertions: "Is this route correct?"
depends on what other devices are advertising, what the fabric topology
looks like, what filters are in play, whether another operator just
changed something. newtron operates on a single device. It has no
visibility into the network-wide state that would make a route
"correct" or "incorrect." Only an orchestrator that sees multiple
devices can make that judgment.

This creates a clean four-tier verification hierarchy:

| Tier | Question | Who Answers |
|------|----------|-------------|
| CONFIG_DB | "Did my writes land?" | newtron (assertion) |
| APP_DB | "Did the route appear locally?" | newtron (observation) |
| Operational | "Is the device healthy?" | newtron (observation) |
| Cross-device | "Did the route reach the neighbor?" | orchestrator |

Orchestrators compose newtron's primitives across devices — they never
re-implement them. When newtrun needs to check CONFIG_DB, it calls
`cs.Verify(n)`. When it needs to read a route, it calls `GetRoute`.

**Return data, not judgments.** A method that returns a `RouteEntry` is
useful to any caller. A method that returns `true`/`false` for "is this
route correct?" encodes assumptions about what "correct" means —
assumptions that break when the calling context changes.

---

## 15. Symmetric Operations — What You Create, You Can Remove

A configuration database without reverse operations only accumulates.
State grows monotonically. Given enough operations over enough time,
the device becomes unknowable — crusted with orphaned entries that no
one remembers creating and no tool knows how to remove. This is not a
hypothetical failure mode; it is the default trajectory of every network
device managed by tools that can create but not cleanly destroy.

Every mutating operation in newtron must have a corresponding reverse.
If newtron can create a VRF, it must be able to delete that VRF. If it
can apply a service, it must be able to remove that service. If it can
bind an ACL to an interface, it must be able to unbind it. No
CONFIG_DB state created by newtron should require a human with
`redis-cli` to clean up.

**Exception: baseline operations.** Device-lifetime initialization
(`setup-device`) writes loopback, BGP globals, VTEP, device metadata,
and optionally route-reflector configuration. These have no individual
reverse — you never tear down BGP from a fabric switch without
rebuilding the device. Their collective reverse is `Reconcile()`, which re-derives the
projection from current intents and delivers it to the device. The
`setup-*` verb signals this lifecycle: no individual reverse exists;
remediation is reconcile.
This is not a gap in symmetry — it is a recognition that baseline
infrastructure is replaced as a unit, not dismantled piecewise. Every
standalone resource operation (create-vrf, apply-service, bind-acl,
etc.) retains a symmetric reverse.

Symmetry is harder than it looks. CONFIG_DB entries have dependencies:
a VRF references interfaces, a VLAN references members, an ACL
references bound ports. A `DeleteVLAN` that leaves orphaned
`VLAN_MEMBER` entries is worse than no delete at all — the orphaned
entries cause silent failures in SONiC daemons that are nearly
impossible to diagnose. Deletion must understand the dependency graph
just as deeply as creation does.

The symmetry extends to composite operations. `ApplyService` creates
VRFs, VLANs, ACLs, BGP neighbors, and a service binding;
`RemoveService` reads the binding and clears what the service owns,
checking whether shared resources are still in use before deleting them.

**A reverse clears the namespace it owns; it does not remove "what was
created."** `RebuildProjection` replays every intent through *current*
specs, so the spec, the projection, and the intent record all report what
a definition says now rather than what it said at apply time — there is no
"what was created" for a reverse to consult. One built to remove a
remembered extent under-deletes as soon as a spec shrinks.

The mechanisms a reverse actually uses, all of them ownership-based:

- **Enumerate from the identity.** `DeleteBGPNeighborConfig` clears
  `ipv4_unicast`, `ipv6_unicast` and `l2vpn_evpn` whether or not a peer was
  configured with them; `unbindQosConfig` clears `QUEUE|<port>|0` through
  `MaxQueuesPerPort-1`, the bound every QUEUE write is validated against.
  Deletes for members never populated are no-op `DEL`s that verify as absent.
- **Read names the forward recorded.** Content-hashed objects cannot be
  guessed, so `ApplyService` records the set it generated as
  `route_policy_keys` and `deleteRoutePoliciesConfig` deletes exactly those
  (§25). This is the mechanism for a space that is not enumerable — not a
  way to remember an extent that is.
- **Walk the intent DAG.** `UnconfigureInterface` dispatches each child's
  own reverse, and `DeleteACL` and `DeleteVLAN` are refused while children
  exist, so the space is empty before the parent goes.

Ownership is also the limit: `DeleteVRF` refuses while interfaces are bound
rather than unbinding them, because those records belong to their
interfaces.

So the baseline exception above is not a different mechanism. `setup-*` has
no individual reverse because the space it owns is the whole device, and
`Reconcile()` is what clears a whole device.

The current operation pairs:

| Create | Remove |
|--------|--------|
| `CreateVLAN` | `DeleteVLAN` |
| `CreateVRF` | `DeleteVRF` |
| `ConfigureInterface` (interface) | `UnconfigureInterface` (interface) |
| `BindIPVPN` | `UnbindIPVPN` |
| `CreatePortChannel` | `DeletePortChannel` |
| `ApplyService` (interface) | `RemoveService` (interface) |
| `BindQoS` (interface) | `UnbindQoS` (interface) |
| `BindACL` (interface) | `UnbindACL` (interface) |
| `AddBGPPeer` (interface) | `RemoveBGPPeer` (interface) |
| `BindMACVPN` (node) | `UnbindMACVPN` (node) |
| `AddBGPEVPNPeer` | `RemoveBGPEVPNPeer` |
| `ConfigureIRB` | `UnconfigureIRB` |
| `CreateACL` | `DeleteACL` |
| `AddStaticRoute` | `RemoveStaticRoute` |
| `SetProperty` (interface) | `ClearProperty` (interface) |

Baseline operations (no individual reverse — remediation is reconcile):
`SetupDevice`. `set-property` is not one of these — it has a real
`clear-property` reverse (`OpSetProperty.Inverse` in the registry) and
belongs in the table above. VLAN membership is not a standalone pair
either — it is a forwarding-mode decision covered by
`ConfigureInterface`/`UnconfigureInterface` (§6).

RefreshService is not a pair — it combines removal and reapplication
as a single operation. When a service's spec changes after it was
applied, RefreshService tears down the old configuration using the
binding (exactly as RemoveService would) and applies the new
definition in its place.

When adding a new operation that creates CONFIG_DB state, the
corresponding removal operation is not optional — it is part of the
feature. Ship both or ship neither. Baseline operations (`setup-*`)
are the sole exception — their reverse is reconcile. (`set-*` is not
baseline: `set-property` reverses with `clear-property`.)

The symmetry extends down to the config generator layer — the pure
functions that construct CONFIG_DB entries (see §29):

| Forward verb | Reverse verb | Example |
|-------------|-------------|---------|
| `create*` | `delete*` / `destroy*` | `createVlanConfig` / `n.destroyVlanConfig` |
| `enable*` | `disable*` | `enableArpSuppression` / `disableArpSuppression` |
| `bind*` | `unbind*` | `bindIpvpn` / `n.unbindIpvpn` |
| `assign*` | `unassign*` | `i.assignIpAddress` / removal via key |

`destroy*` is reserved for cascading teardowns that scan ConfigDB for
dependent entries (members, VNI mappings, etc.) and remove them all.
Simple `delete*` removes a single entry. When adding a new forward
config generator, the reverse must be added in the same commit.

### Shared resources make reversal a domain problem

A VRF serves multiple services. A filter binds to multiple interfaces.
A QoS policy applies to several ports. Creation handles sharing via
idempotency — `ApplyService` checks whether the VRF already exists
before creating it. But removal cannot simply invert the creation: if
two services share a VRF and one is removed, the VRF must stay.

This is why **mechanical ChangeSet reversal is unsafe.** A ChangeSet
records low-level CONFIG_DB mutations (HSET, DEL) but not the sharing
context in which they were made. Reversing those mutations would delete
a VRF that two services share, remove a filter still bound to another
interface, or tear down a VTEP that other overlays depend on. Every
removal path consults the intent records for remaining consumers before
deleting shared resources — a domain judgment that no mechanical reversal can
replicate.

Only domain-level reverse operations (`RemoveService`, `UnbindACL`,
`UnbindQoS`) have the context to determine whether a shared resource
can be safely removed. Dependency checking now scans the node's intent
collection (actuated intents) in addition to CONFIG_DB, ensuring that
shared resource removal accounts for all declared consumers — not just
what happens to be present in the database at scan time. Rollback is
therefore an orchestrator concern: if an orchestrator applies services to
three interfaces and the second fails, it calls `RemoveService` on the
first — not "reverse the first ChangeSet." newtron provides
reference-aware building blocks; the orchestrator decides when to
invoke them.

**If newtron creates it, newtron must be able to remove it. No orphans,
no manual cleanup, no `redis-cli` required.**

### Never enter a state you can't recover from

Symmetric operations guarantee that every forward action has a reverse.
But the reverse only helps if you can find what needs reversing. If a
process crashes mid-apply, the in-memory ChangeSet is lost — the
reverse operations exist but nobody knows to call them.

The intent record solves this: before applying, record what you intend
to do. If the process dies, the record survives. But this only works
if the record is actually written. If the intent write fails and you
proceed anyway, you've entered a state where crash recovery is
impossible — the device may have partial CONFIG_DB writes, but no
record of what was attempted. The next operator has no breadcrumb to
follow; they're left with `redis-cli` and guesswork.

The rule: **if the safety net cannot be established, do not create a
situation that needs one.** A failed intent write aborts the operation.
One mechanism, not two: the record leads the ChangeSet it describes, so an
incremental delivery must write it before the entries it covers, while a
composite gets this for free — the record commits inside the same
MULTI/EXEC as the entries, or nothing commits.
This is not excessive caution — it is the minimum condition for
recoverability. Proceeding without the intent is proceeding with the
assumption that nothing will go wrong, which is exactly the assumption
that crash recovery exists to challenge.

### Structural proof over heuristic detection

When detecting whether a previous operation left orphaned state, use
structural facts — not heuristic thresholds.

The original intent detection used a staleness heuristic: read the
intent, compare its last activity timestamp against a TTL, declare it
stale if the TTL expired. This worked most of the time, but introduced
questions: What if the TTL is too short? What if the clock is skewed?
What if the process is just slow?

The structural proof is simpler: **the projection derived from intent
replay either matches the device or it doesn't.** If a process crashes
mid-apply, the drift guard on the next connect detects that the
projection (from NEWTRON_INTENT records) diverges from actual
CONFIG_DB. `Reconcile()` re-delivers the projection. No timer, no
threshold, no edge cases.

This pattern applies beyond intent records. Anywhere a heuristic
(timeout, polling interval, retry count) is used to detect a condition,
ask first: is there a structural fact that already proves it? A file
that exists proves it was written. A process that responds proves it's
alive. Structural proofs are binary — they are either true or false.
Heuristics have thresholds, and thresholds have edge cases. One timer
survives, named as what it is: a crashed lock-holder can prove nothing,
so the device lock in STATE_DB carries a one-hour expiry as its
liveness backstop. The lock guards concurrency, nothing more —
detecting what a crash left behind is the projection comparison above,
which needs no clock.

### Symmetry is an axis, not a direction

Create-and-remove is the axis that accumulates state when it breaks. newtron has
paid for the other two as well — a write that gained a dimension or a field its
read did not, and a write that could persist what the loader would later reject.

**Every write has a matching read.** Spec writes are scope-aware: a service,
filter, or QoS policy can be authored at network, zone, or node scope. For a
while the *reads* were not — `GET .../{kind}/{name}` always returned the network
base, so an operator could write a zone override and never read it back. The same
shape recurred one field down: `create-service` accepted a `routing` block, but
`ServiceDetail` omitted it, so a routed service's `peer_as` could be dropped and
the read looked identical to a healthy service until apply time failed for want
of a peer AS. Both are one defect — a write surface that grew a dimension or a
field the read surface did not. The scope selector now rides the show endpoints,
and every field `create-service` accepts is returned by the service read.

**Every load-time check is a write-time check.** The loader validates a QoS
policy in full — queue count, unique queue names, weight rules, DSCP ranges. An
incremental write that checks only that the target slot is free will persist a
policy the loader then rejects: two queues of the same name go to disk
atomically, with a 200, and the network fails to register on the next load — a
successful write that manufactured unloadable state. The invariant must live in
one validator the writer and the loader both call, so write-time validation is a
superset of load-time validation and a write can never produce what a load
refuses.

---

## 16. Verb Vocabulary — The Name Is the Lifecycle Contract

The leading verb of an operation name is not a style choice — it is a
contract about the operation's lifecycle behavior. An operator who knows
the verb knows whether a teardown command exists, what it's called, and
what happens if one doesn't exist — without consulting documentation.

| Verb | Lifecycle | Reverse | Examples |
|------|-----------|---------|----------|
| `setup-*` | Device-lifetime. Done once at provisioning. | reconcile | `setup-device` |
| `set-*` | Field assignment. Per-resource. | `clear-*` | `set-property`/`clear-property` |
| `create-*` | Named resource with independent lifecycle. | `delete-*` | `create-vrf`, `create-vlan` |
| `add-*` | Instance in a collection. | `remove-*` | `add-bgp-peer`, `add-static-route` |
| `bind-*` | Relationship between resources. | `unbind-*` | `bind-ipvpn`, `bind-acl`, `bind-qos` |
| `apply-*` | Composite (service, policy). | `remove-*` | `apply-service` |
| `configure-*` | Multi-field configuration of existing resource. | `unconfigure-*` | `configure-interface` |

QoS uses `bind-qos` / `unbind-qos` (not `apply-*`) because a QoS policy is a shared
device-wide object referenced by per-interface bindings — the same shared-object model
as ACLs and IP-VPNs (§24).

Two rules follow:
- `setup-*` and `set-*` = no individual reverse. Remediation is
  reconcile. A developer adding a `setup-*` operation knows they need
  no reverse implementation.
- Every other verb has a specific reverse verb. A developer adding a
  `create-*` operation knows they must also implement `delete-*` in the
  same commit (§15).

This extends §32 (verb-first naming) from a style preference to a
behavioral contract, and refines §15 (symmetric operations) with a
vocabulary that encodes the symmetry into the name itself.

---

## 17. Operation Granularity — Coherent, Not Minimal

An operation is the smallest unit that leaves the device in a
consistent, independently useful state. This determines what gets one
intent record, one ChangeSet, one API call, and one reverse operation.

**Too small** — splitting below the coherence boundary:

- Produces partial state that can't function alone. A switch with BGP
  globals but no loopback has an ASN that points nowhere. A VTEP without
  BGP has a tunnel that can't learn any routes. These fragments are not
  operations — they are implementation steps of one operation.
- Proliferates intent records. Five records for one conceptual activity
  (set up this switch) means five crash recovery decisions, five
  reconstruction orderings, and five places where partial completion
  leaves the device broken.
- Forces operators into multi-step sequences where failure mid-sequence
  leaves a non-functional device with no single "undo."

**Too large** — combining past the coherence boundary:

- Loses independent lifecycle management. A VRF created inside a giant
  "provision-everything" operation can't be added later without
  reconciling. A service applied inside the same operation can't be
  removed independently.
- Makes the reverse operation all-or-nothing. If everything is one
  operation, the only reverse is reconcile.
- Prevents the incremental operations that operators use daily.

**The test**: if this operation completes but nothing else runs afterward,
is the device in a state that makes sense? A device after `setup-device`
has a functioning baseline — loopback reachable, BGP running, VTEP ready.
That makes sense. A device after `configure-loopback` alone has an IP
address on lo but no routing protocol to advertise it. That doesn't make
sense.

The baseline collapse is the canonical example: `set-device-metadata`,
`configure-loopback`, `configure-bgp`, `setup-vtep`, and
`configure-route-reflector` became one `setup-device` because none of
them produce a coherent state alone. Meanwhile `create-vrf`, `create-vlan`,
and `apply-service` remain separate because VRFs, VLANs, and services
have independent lifecycles — each is useful on its own and removable
on its own.

This principle connects to:
- §15: the operation boundary defines what has a symmetric reverse
- §19: one operation = one intent record
- §11: one operation = one ChangeSet

---

## 18. Write Ordering and Daemon Settling

CONFIG_DB is a flat key-value store, but its consumers are not. The
daemons that react to CONFIG_DB changes — orchagent, vlanmgrd, vrfmgrd,
intfmgrd, bgpcfgd, frrcfgd — impose an invisible dependency graph on
entries that Redis itself knows nothing about. Write entries out of
order and Redis reports success. The daemon silently ignores the entry,
crashes, or enters an unrecoverable state. The database accepts it; the
system rejects it — and the rejection is silent.

This is not theoretical (see RCA-037). During provisioning of the
2node-ngdp topology, switch2 received a VRF entry (`VRF|CUSTOMER`) and
a VRF-bound interface entry (`INTERFACE|Ethernet2` with
`vrf_name=CUSTOMER`) in the same atomic Redis pipeline. CONFIG_DB was
perfect — every entry present, every field correct. But Ethernet2 had
no IP address and no VRF binding in the kernel. Pings failed. Health
checks failed. Nothing in any log said why.

The root cause: two daemons processed related entries from the same
burst of keyspace notifications. intfmgrd saw `INTERFACE|Ethernet2`
and ran `ip link set Ethernet2 master CUSTOMER` — but vrfmgrd hadn't
created the CUSTOMER kernel device yet. The command failed silently.
intfmgrd did not retry. By the time vrfmgrd finished creating the VRF,
intfmgrd had moved on. The interface remained unbound forever — in the
kernel, not in CONFIG_DB. The database said the device was configured.
The device was not.

Writing the VRF and the interface as two separate operations — the
second only after the kernel VRF device exists — never hits this race:
by the time intfmgrd sees the interface, vrfmgrd has materialized the
device (RCA-037's "why Vrf_dp_test works"). Note what this is and isn't.
Ordering entries *within a single delivery* does not help — a composite
commits them together and the daemons still race, which is exactly how
this bug reproduces at cold provision. What separates them is time.
Where that settling can't be arranged ahead, the binding is verified
afterward and re-driven if the kernel dropped it, because intfmgrd does
not retry (RCA-037). So the rule has two halves: order entries within a
delivery so a daemon consuming them in sequence sees parents first, and
for a dependency that crosses daemons into the kernel, gate on the
downstream state settling — a `pollUntil`, not a sleep.

### The dependency chain

SONiC YANG schemas define cross-table references — a CONFIG_DB entry
that references another table cannot be processed until the referenced
entry exists. These references create a directed dependency graph.
The critical chains:

```
VLAN            -→  VLAN_MEMBER      -→  (interface must exist)
VLAN            -→  VLAN_INTERFACE   -→  VRF (via vrf_name reference)
VRF             -→  BGP_GLOBALS      -→  BGP_NEIGHBOR  -→  BGP_NEIGHBOR_AF
VRF             -→  INTERFACE (via vrf_name)
VXLAN_TUNNEL    -→  VXLAN_EVPN_NVO   -→  VXLAN_TUNNEL_MAP
ACL_TABLE       -→  ACL_RULE
SCHEDULER       -→  QUEUE (via bracket-ref)
DSCP_TO_TC_MAP  -→  PORT_QOS_MAP (via bracket-ref)
```

### Ordering within a delivery, a fact-gate across daemons

Write ordering is enforced structurally — by the order entries appear in
the slice returned by config functions — not by inserting `time.Sleep`
between writes:

- Config functions return entries in dependency order. Callers
  concatenate them in the correct sequence.
- Composite delivery sends entries to Redis as a single MULTI/EXEC
  transaction, preserving dependency order.
- Incremental operations write entries to Redis sequentially in
  dependency order.

There are no `time.Sleep` calls in the write path. If a developer feels
the need to add a sleep between CONFIG_DB writes, it means the ordering
is wrong or the daemon has a bug — both of which deserve investigation,
not a timing band-aid. "No sleeps" is not "no waits": a sleep is a timer,
while the settling gate a cross-daemon kernel dependency needs (the race
above) is a `pollUntil` on a structural fact — the kernel device
exists — proceeding the instant it does. A wait on a fact, not a clock
(§15).

### Daemon settling time

Redis accepts entries instantly, but daemons need time to process them.
When a MULTI/EXEC transaction commits hundreds of entries atomically,
every subscribed daemon receives a burst of keyspace notifications
simultaneously. SONiC devices — despite running the same NOS — vary
significantly in daemon timing. The same CONFIG_DB write can settle in
under a second on one device and take thirty seconds on another,
depending on the hardware platform, the ASIC, and the SONiC release.

| Daemon | Operation | Typical Latency |
|--------|-----------|-----------------|
| vrfmgrd | VRF → kernel netdev | <1s – 5s |
| intfmgrd | Interface VRF binding | 1–30s |
| orchagent | VLAN/VRF/EVPN → SAI | 60–90s+ |
| bgpcfgd | BGP config → FRR | <1s |
| frrcfgd | VRF VNI → FRR | 1–2s |

These latencies matter in two contexts:

1. **Post-provisioning convergence.** After `Reconcile()` delivers
   the full config, daemons need time to process everything. Test suites
   handle this with polling-based health checks (`pollUntil` with
   configurable timeout and interval), not hardcoded sleeps.

2. **Inter-daemon races.** When two daemons process related entries from
   the same atomic commit, one may finish before the other creates a
   prerequisite. These are documented as RCAs with root causes and
   workarounds.

**Within one delivery, write ordering is a compile-time property: config
functions encode it in the slice they return. Across daemons it is not
orderable — a dependency crossing a daemon boundary needs a `pollUntil`
on the fact it waits for. Either way the wait is on a fact, never a clock:
no `time.Sleep` in the write path, and suites verify settling by polling.**

**When adding a new CONFIG_DB table:**

1. Identify its YANG dependencies — what must exist before it.
2. Place its entries after the dependency in the creation order.
3. Place its deletion before the dependency in the removal order.
4. If tests reveal a daemon race, document it as an RCA. Do not add
   `time.Sleep` to the write path.

---

# Part V: What the Node Records

Operations flow through the Node and produce CONFIG_DB entries. But
the Node must also remember what it has done — for crash recovery, for
drift detection, for teardown months later by someone who wasn't there
when the operation was applied. These four principles govern what the
Node records and why.

## 19. Unified Intent Model

CONFIG_DB entries are ephemeral explanations of what the device should
do right now. They say nothing about who created them, why, or what
else was created alongside them. An operator who returns six months
later to remove a service finds entries but no provenance — no way to
know which entries belong to that service, which are shared with
others, and which were edited by hand after the original apply. Without
a record of what was intended, teardown is guesswork and drift
detection is impossible.

The intent record fills this gap. It is a composite of primitives,
bound to a resource, with a state lifecycle. The resource might be an
interface (service intent), a device (baseline intent), or a VRF (routing
intent) — the record structure is the same. Operation identifies which
composite was applied. Name references the spec that was consumed, if any.
Params carry the resolved values that were actually written — the ground
reality for teardown and reconstruction.

There is no separate "declared but not yet applied" state — the
NEWTRON_INTENT schema's `state` field admits exactly one value,
`actuated`. `writeIntent` prepends the record to the ChangeSet that
carries its CONFIG_DB entries, so the receipt lands before the config
and configuration never exists without a record explaining it. The
incremental `Apply` writes entries one at a time, so a crash can leave a
receipt whose entries were only partly written — and that is fine: on
the next connect the projection is replayed from whatever records the
device carries, the drift guard compares it against actual CONFIG_DB,
and whatever a crash left half-written surfaces as ordinary divergence
for `Reconcile()` to re-deliver. No zombie detection, because the
receipt is always there to replay from.

There is no type discriminator field that says "this is a service intent"
or "this is a VRF intent." The Operation field (e.g., `apply-service`,
`setup-device`, `create-vrf`) identifies the composite that was applied,
and the code path for that operation knows what Params to expect. Adding a
new operation type requires no schema change to the intent record — only a
new Operation value and the corresponding forward/reverse implementations.

The Node intermediates all intent. On connect, the node loads existing
intent records from CONFIG_DB. Mutations (apply, remove, refresh) update
the node's intent collection as part of the operation. In offline mode,
intent records accumulate alongside projection entries. In actuated mode,
the Node replays intents from the device's NEWTRON_INTENT records to
reconstruct the projection. This makes the Node the single point of
intent truth for its device — whether offline, connected, or actuated.

Rollback operates at the intent level, not the ChangeSet level. To roll
back an operation, the orchestrator calls the domain-level reverse for that
intent (RemoveService, UnbindQoS, etc.). Shared resources are handled by
the same dependency-aware logic described in §15: the reverse operation
scans actuated intents for remaining consumers before deleting shared
infrastructure. Mechanical ChangeSet reversal remains unsafe for the same
reason it has always been unsafe — it lacks the sharing context that only
domain operations possess.

This unifies the former NEWTRON_SERVICE_BINDING with the general
NEWTRON_INTENT model. Service bindings were always intent records — they
captured what was applied, served as the sole input for teardown, and
carried enough information for reconstruction. The unified model simply
recognizes that every newtron-managed resource deserves the same
treatment: a persistent record of what was applied, surviving crashes,
sufficient for both reversal and drift detection, bounded by
infrastructure rather than time.

---

## 20. On-Device Intent Is Sufficient for Reconstruction

The device carries enough intent to reconstruct its expected CONFIG_DB
state. `NEWTRON_INTENT` records which operations are applied to
which resources, with all parameters needed for both teardown and
reconstruction. Combined with current specs, the intent record tells you
exactly what CONFIG_DB entries should exist. No external history, no
journal replay, no off-device state needed.

This closes the gap between provisioning (topology-defined baseline)
and the evolved device (post-provision operations). The topology
provisioner calls the same methods on an offline Node (`SetupDevice`,
`ApplyService`, etc.); `ExportEntries()` yields the expected CONFIG_DB
after provisioning. The intent records give you everything that happened
since — each one carries enough information to replay via
`IntentsToSteps` + `ReplayStep` and produce the incremental CONFIG_DB
entries. Together, they reconstruct the full expected state at any
point in the device's lifetime.

The existing principle "intent records must be self-sufficient for reverse
operations" (§15) extends here: **intent records must be self-sufficient for
reconstruction of expected state.** Teardown is one consumer; drift
detection is another. Same data, different purpose.

Some reverses read sibling intents, not only their own record (universal
§20: self-sufficiency is a property of the store). When a service's
per-member policy is derived from a binding and a VLAN's membership
(`irb-service-redesign.md`), tearing down one member's rows reads the sibling
`interface|<name>|vlan|<id>` membership intents from the intent DB to know which members
remain — never the service spec. §15's "never re-resolve specs at removal"
holds exactly: sibling intents are the intent DB, not specs.
`TestOpRoundTrip` already replays the *whole* intent DB
(`IntentsToSteps(configDB.NewtronIntent)` onto a fresh node), so joint
reconstruction is the mechanism it exercises today — the per-member-policy reverses
land inside an enforcement that already drives them as production does.

This makes a specific demand on intent record design: every field needed to
regenerate the expected CONFIG_DB entries must be stored in the intent record.
When adding a new forward operation, ask not only "can the reverse find
everything it needs in the intent record alone?" but also "can reconstruction
regenerate the expected entries from the intent record alone?" If a future
forward operation creates infrastructure that the intent record can't
reconstruct, drift detection breaks silently — and there is no test
that catches it until someone asks "why doesn't drift show this entry?"

### Orphaned intents — when a referenced spec is gone

Reconstruction replays each intent against *current* specs (§21), so an intent
can name a spec that was removed or renamed after it was applied — an
**orphaned intent**. This is where "the intent DB is authority" (§5) and
"reconstruct from current specs" (§21) collide, and the specs win: an orphaned
intent is config with no backing definition — reconcilable drift, not a fatal
inconsistency.

Two rules follow:

- **Reconstruction tolerates it.** A replay step that fails *solely* because its
  spec no longer resolves (`spec.NotFoundError`) is skipped, not fatal — a
  device must stay readable; one orphaned intent must not 503 every read of it.
  The skip covers two classes — a spec that no longer resolves
  (`spec.NotFoundError`) and an intent whose preconditions no longer hold on the
  current device (`util.ErrPreconditionFailed`, e.g. a bind-qos recorded against
  an IRB the capability gate now refuses); both are left in place to show as
  drift. Any other replay error still aborts, so reconstruction never silently
  swallows a real fault. Both skip sites must preserve the typed error through
  wrapping (`%w`). (`node.replaySteps`.)
- **The orphan surfaces as drift, and is deletable.** Skipping leaves the
  orphan's config out of the projection, so it shows as drift against the
  device's actual CONFIG_DB. Removing it needs no spec — the reverse operation
  is self-sufficient from the intent record (§15: "never re-resolve specs at
  removal"). An intent actuated on the device but missing from the specs *should
  be deletable*: reconcile removes its config and the stale intent record.
  Deleting orphaned device intents is the correct reconcile outcome, not a
  refusal to read.

**The device carries its own intent — not as history, but as living
records that evolve as operations are applied and removed.**

---

## 21. Reconstruct, Don't Record

§11 through §18 govern the lifecycle of a single operation: build a
ChangeSet, preview it, validate it, apply it, verify it, reverse it.
But an operator eventually asks a question that spans the device's
lifetime: "does this device match what I intended?" This principle
answers that question without introducing an append-only journal or any
mechanism that grows with time.

The question "what should this device look like?" is always answerable
from three persistent inputs: specs (on disk), node spec (on disk),
and intent records (in CONFIG_DB). Reconstructing expected state from
these inputs — by creating an offline Node from specs and intents,
running the same code paths that provisioning and operations use (§1)
— is cheaper, simpler, and more correct than maintaining a
chronological journal and replaying it. Reconstruction works because
the offline Node IS the expected state: the same operations that
produced the real CONFIG_DB entries produce identical entries when run
against the projection.

A journal is a second copy of information that already exists in a more
authoritative form. Specs change; the journal doesn't know. Profiles
change; the journal doesn't know. The reconstruction approach uses
current specs by definition — there is no stale copy to diverge.

This principle extends §14 (verify writes, observe the rest) from
immediate to historical. newtron can verify the cumulative effect of
all its writes against current intent at any time — not just immediately
after each operation — by reconstructing expected state and diffing
against actual CONFIG_DB.

CONFIG_DB contains intent — what the device should look like — not
history. The intent record (§19) is intent: "this should exist."
Completed operation history is not intent. It belongs in
structured logging or an external store, not in the device's
configuration database.

**Derive expected state from authoritative sources; don't maintain a
parallel record of it.**

### Remediation is reconcile

Drift detection produces a precise diff — missing entries, extra entries,
modified fields. The natural question is: why not apply a surgical fix?
Add the missing entry. Delete the extra one. Correct the modified field.

The answer depends on where the surgical fix lives. A surgical remediator
outside `Reconcile()` is a second write path. It would construct CONFIG_DB
entries outside the Node's operation pipeline — without ChangeSet tracking,
without schema validation, without precondition checks, without intent
recording. It would bypass the one-code-path thesis to fix a problem that
the one-code-path thesis detected. The cure would undermine the diagnostic.

Drift remediation is reconcile: rebuild the projection from intent
replay (§1), deliver it via `Reconcile()` (§10), verify it landed
(§14). The same code path that detected the drift produces the fix.
No second system.

`Reconcile()` supports two modes. Full mode performs `config reload` +
`ReplaceAll()` — a complete overwrite of the device's CONFIG_DB from the
projection. Every subscribing daemon tears down and rebuilds internal state
for every entry it watches, whether drifted or not. Delta mode performs
`DiffConfigDB` + `ApplyDrift()` — it patches only the drifted entries
identified by drift detection, without a config reload. Delta mode is the
surgical fix: it applies targeted writes, but through the same
`Reconcile()` method. The entries it writes were already validated when
originally rendered into the projection. Both modes live inside the same
`Node.Reconcile()` call;
the mode is a parameter, not a code path. The anti-pattern is a remediator
that bypasses `Reconcile()` entirely — not one that writes fewer entries.

---

## 22. Dual-Purpose Intent — User Params and Resolved Params

Each intent record stores two kinds of parameters:

- **User params**: what the operator requested. Service name, IP address,
  peer AS, VRF name. These are the inputs to the operation — the
  topology step in flat form.
- **Resolved params**: what was actually derived from specs and written
  to CONFIG_DB. L3VNI, VLAN ID, route map names with content hashes.
  These are the outputs of spec resolution — values the operator didn't
  specify but that the operation computed.

The record is the union. The two purposes read different fields:

**Snapshot** (§21) extracts user params only. When `IntentsToSteps` exports
an intent as a topology step, it emits `service: transit` and
`ip_address: 10.1.1.1/30` — not `l3vni: 1001` or `route_map_in:
RM_IN_A1B2C3D4`. Replay re-derives resolved values from current specs.
This is what §21 demands: derive expected state from authoritative
sources, not from a frozen copy.

**Teardown** (§20) reads resolved params. When `RemoveService` tears
down a service, it reads `l3vni`, `vrf_name`, and `route_map_in` from
the intent record rather than re-resolving specs.

State the guarantee exactly, because it is narrower than the phrasing
invites. Teardown calls no resolver, so it survives a spec being
**deleted** — the case that would otherwise fail precisely when teardown
is the remedy. It does not read what was applied. `RebuildProjection`
replays each intent through *current* specs and `writeIntent` replaces
the record wholesale, so a resolved param holds what the specs said at
the last rebuild. Whether any single one survives that rebuild is
decided per operation by its replay step — `bind-ipvpn` threads
`vrf_name` back in, while `l3_vni` and `route_targets` beside it are
resolved afresh — so the record is a mixture, with nothing marking which
half is which.

If you snapshot resolved params, you bake in stale spec values —
reconstruction produces outdated expected state and §21 breaks. If
teardown re-resolves specs, it fails outright once a spec is gone —
§20 breaks. The union satisfies both because the two consumers read
orthogonal fields.

When adding a new operation, ask two questions:
1. "Which params does the operator specify?" → those are user params,
   Snapshot emits them.
2. "Which additional values does the operation compute from specs?" →
   those are resolved params, teardown reads them.

If a resolved value is needed for teardown but missing from the intent
record, teardown silently breaks when specs change — and recording it is
not the remedy, because a rebuild rewrites it. The remedy is for the
reverse not to need it: clear the namespace the resource owns rather
than recomputing its extent (§15). If a user param is
missing, Snapshot produces an incomplete step that fails on replay. Both
are silent failures caught only when someone eventually exercises the
round-trip.

---

## 23. Bounded Device Footprint

Every newtron-owned record in CONFIG_DB must have a cost proportional
to the device's physical infrastructure (ports, interfaces, VLANs) or
bounded by a fixed constant — never proportional to the number of
operations performed over time.

CONFIG_DB is operational infrastructure: `config save` serializes it,
`config reload` deserializes it, daemons scan it at startup. Unbounded
growth degrades device operations for data that no SONiC daemon will
ever consume.

The intent record is O(resources) per device — one per managed resource
(interface, VRF, overlay), captured as current state rather than a
journal — re-applying a resource updates its one record in place. A
bounded rollback history would follow the same rule, but is not written
today; `NEWTRON_HISTORY` exists as a reserved, drift-excluded table
awaiting it. Neither the intent DB nor that reserved table grows with the
number of operations performed over the device's lifetime.

This principle killed the append-only journal design: after seven years
of operations, CONFIG_DB would be dominated by thousands of history
entries that no SONiC daemon reads, slowing every `config save`,
`config reload`, and `KEYS *` scan. The fix was not to add compaction
or archival — it was to recognize that history does not belong in the
configuration database at all. Audit history belongs in structured
logging or an external store. CONFIG_DB is for intent.

When adding a new newtron-owned CONFIG_DB table, ask: **"does the entry
count grow with time or with infrastructure?"** If the answer is time,
either cap it with a fixed bound (rolling history) or move it out of
CONFIG_DB entirely.

---

# Part VI: Shared Objects and Policy

Parts I–V treat each operation as self-contained: one ChangeSet, one
interface, one service. But CONFIG_DB resources are not always
self-contained. ACLs, route maps, prefix sets, and peer groups are
shared — created by one operation, consumed by many, and dangerous to
delete before the last consumer is gone. These three principles govern
how shared objects coexist with independent lifecycles.

## 24. Policy vs Infrastructure — Shared Objects Have Independent Lifecycles

Universal §24 owns the concept: infrastructure objects are 1:1 with an
interface and die with it, while policy objects are shared and must
outlive any single consumer — conflating them forces a choice between
premature deletion and permanent leakage. newtron answers it with two questions:
which rows exist for one interface and which for many, and — for a shared
row — is its name derived from its content or from what it is?

| | Build the new version, switch members to it | Change it where it stands |
|---|---|---|
| **Policy** | `ACL_TABLE`, `ROUTE_MAP`, `PREFIX_SET`, `COMMUNITY_SET` | `DSCP_TO_TC_MAP`, `TC_TO_QUEUE_MAP`, `SCHEDULER` |
| **Infrastructure** | — none today | `VRF`, `BGP_PEER_GROUP`, `BGP_PEER_GROUP_AF`, `VLAN`, `VXLAN_TUNNEL_MAP` |

The distinction is not taxonomic. It drives the implementation of every
create and every delete.

Per-interface rows are 1:1 with an interface's service binding — they
exist because the interface needs them and die when it is done with them.
A `BGP_NEIGHBOR` for transit peering on Ethernet0 exists because
Ethernet0 has a transit service. Remove the service, remove the neighbor.
No ambiguity, no scanning.

Shared rows are N:1 — many interfaces reference one `ACL_TABLE` or one
`VRF`. That changes every lifecycle question. Creation must be
idempotent: the second interface that needs `PROTECT_RE_IN` must not
re-create it. Deletion must be reference-aware: the first interface
removed must not destroy what three others still depend on. The object
exists because the *network* needs it, not because any single interface
does.

Membership between the two is derived, not stored twice.
`aclPortsFromIntents` computes an ACL's port list from the binding
intents; `isQoSPolicyReferenced` and `childlessExcept` answer "does
anyone still need this?" from the intent DAG. CONFIG_DB carries the
delivered answer in one of two shapes: `ACL_TABLE.ports` and
`BGP_PEER_GROUP_AF.route_map_in` sit on the shared row, while `vrf_name`
on an `INTERFACE` row and `peer_group_name` on a `BGP_NEIGHBOR` sit on
the member. Neither is a third kind of row.

The lifecycle rules follow from the identity model: infrastructure
entries are created on `ApplyService` and deleted on `RemoveService`.
Policy objects are created on first reference and deleted when the
*last* reference is removed — they persist across individual service
removals as long as at least one consumer remains. This is not
reference counting as an optimization; it is the only correct
behavior. An ACL that protects four interfaces must survive the
removal of three.

The **bridge domain** a service assembles follows the same split. The **VLAN and its
L2VNI** are shared objects — many members and services reference one VLAN — so they
are reaped on the *last* consumer, not with any single one — named for what they are,
changed where they stand, and shared-lifecycle throughout. A port's **access membership** is per-interface infrastructure: it exists
because a service put the port in the VLAN, and dies with that service. It follows
that operator config a service overlaps is reaped along with the service — an operator
membership or VLAN survives only while no service overlaps it. One last-consumer test
governs every shared object — VLAN, L2VNI, SVI, VRF — so reference-aware reversal is
one mechanism, not a special case per object.

The separation is what lets a name encode content (§25): because these
objects have identities independent of any interface, a change of content
can surface as a change of name rather than a silent edit to a row that
members are using.

---

## 25. Content-Hashed Naming — Version Shared Objects by What They Write

Universal §25 owns the concept: rewriting a composed rule in place puts
rules nobody wrote into force while it happens, so a change of content
builds a new object instead — which needs a name that tells one version
from the next, and settles a second problem on the way, since a forward
create and a reverse delete hours apart never have to agree on anything
but the content they were built from. In newtron shared policy objects (ACLs, route
maps, prefix sets, community sets) carry an 8-character content hash in
their CONFIG_DB key:

```
ACL_TABLE|PROTECT_RE_IN_1ED5F2C7
ROUTE_MAP|ALLOW_CUST_IMPORT_A1B2C3D4|10
PREFIX_SET|RFC1918_5F2A8B3E|10
```

The hash is computed from the **generated CONFIG_DB fields** — the
actual key-value pairs that would be written to Redis — not the spec
definition. Sorted keys, sorted entries, SHA256, first 4 bytes as
uppercase hex. This means:

- Future newtron versions that add new CONFIG_DB fields automatically
  produce different hashes (correct — new fields = new content).
- No separate "canonical form" to maintain, no version field to forget
  to bump.
- The hash is literally "what would this policy write to Redis?"

When policy objects reference each other, their hashes cascade
bottom-up. PREFIX_SET hashes are computed first, then ROUTE_MAP
entries reference those hashed PREFIX_SET names. A prefix list content
change propagates through the chain automatically — ROUTE_MAP gets a
new hash because one of its referenced objects changed. The cascade
stops at the peer group, where it becomes a field update rather than
a name change.

An unchanged spec yields an unchanged hash, so refreshing the service is
a no-op for that object. A changed spec yields a new name, so every
binding replays to it: `ApplyService` re-derives the name from the
current filter each time it runs, which means the expected state moves
for every member at once and any device still holding the old object is
in drift until it is reconciled. There is no state in which some members
use the old object and some the new — the projection is a function of the
intent records and the specs as they stand, and yields exactly one name.

### Hash placement

The hash is the last component of the name — `{SERVICE}_{DIRECTION}_{HASH}`,
as in `TRANSIT_IMPORT_A1B2C3D4`. Nothing in teardown depends on that
placement. `createRoutePolicyConfig` returns the name it generated
alongside the entries, `ApplyService` records the set on the service
intent as `route_policy_keys`, and `deleteRoutePoliciesConfig` takes that
list and deletes exactly those keys — it never searches CONFIG_DB. The
ordering is for whoever reads a `KEYS` dump: names group by service when
they sort.

### Stale objects after a refresh

Refreshing a service after a spec edit leaves the old-hash objects
behind — nothing references them, but nothing has removed them either.
`RefreshService` resolves it by difference: `diffRoutePolicyKeyCSV`
compares the `route_policy_keys` the service recorded before the change
against the set recorded after, and the difference is deleted. No scan is
needed, because the record of what was created is the record of what to
remove.

That is also why `route_policy_keys` exists at all, and why nothing like
it exists for a QoS policy's queues. A content-hashed name cannot be
guessed back, so the forward hands its generated names to the record and
teardown deletes exactly those. An identity-named resource needs no such
record: its keys follow from the name, so its reverse clears the namespace
directly — `unbindQosConfig` sweeps the port's queue indices without
consulting anything (§15).

### Delivery order does not yet take the option

Content-derived naming exists so a replacement can be built while the
original is still in force: new content means a new name, so both exist at
once and members move from one complete rule set to the other, never
through a partial one.

`ConfigDBClient.ApplyDrift` does not take that option. It applies every
delete before any write, so a reconcile carrying a filter change removes the
superseded `ACL_TABLE` first — and with it the `ports` field that bound it to
interfaces. For that interval those ports carry no filter at all: traffic
that should be dropped is forwarded. That is the state the naming was
designed to make impossible, reintroduced at delivery.

The pipeline being a Redis transaction does not close it. No reader observes
a torn state, but each command still raises its own keyspace notification, so
the daemon processes a removal and then a creation — the same reason a
`DEL`+`HSET` pair tears state down where a field diff does not (§48). Nor is
a guard missing: after a filter changes, the superseded row is genuinely
absent from the projection, so deleting it is correct. Only the order is
wrong, and writing the replacement first would cost nothing.

## 26. BGP Peer Groups — The Protocol's Native Sharing Mechanism

Universal §26 owns the concept: N individual neighbor updates scale
linearly, but BGP's native peer-group template makes shared-policy
propagation O(1) — one write instead of N, with no window where half
the neighbors have diverged. In newtron a `BGP_PEER_GROUP` is named
after the service, neighbors reference it, and shared attributes (route
maps, admin status) live on `BGP_PEER_GROUP_AF`:

```
BGP_PEER_GROUP|TRANSIT                  → { admin_status: up }
BGP_PEER_GROUP_AF|TRANSIT|ipv4_unicast  → { route_map_in: ..., route_map_out: ... }
BGP_NEIGHBOR|default|10.1.0.1           → { peer_group: TRANSIT, asn: 65002 }
```

When a route map hash changes, one update to the peer group AF
propagates to all neighbors. One write instead of N. One notification
event instead of N. No window where half the neighbors have diverged.

Peer groups are created on first `ApplyService` for a service with BGP
routing, and deleted when the last interface using that service is
removed. Topology-level underlay peers (spine-leaf links) do NOT use
peer groups — each has unique attributes derived from the specific link.

---

# Part VII: Code Architecture

Parts I–VI describe what the system guarantees. These nine principles
encode those guarantees into code structure — file boundaries, method
placement, type hierarchies — so that the architecture is a property
of the code, not an intention documented above it.

## 27. Single Owner Per Data Object

The ChangeSet (§11) is the single representation of what an operation
does. That guarantee breaks if two files construct entries for the same
table with different field sets — the ChangeSet faithfully records
whichever construction site ran, and the inconsistency surfaces as a
daemon failure on a different platform, hours later.

A CONFIG_DB table is one kind of data object — a structured chunk of
state with an implicit schema and dependent consumers. The same failure
mode applies to every kind: a spec file, a runtime allocation, a
counter in shared memory. Two writers operating against an implicit
shared schema diverge silently the moment either evolves; the
inconsistency surfaces later, somewhere unrelated.

Every data object that admits no multi-writer story has exactly one
owner. In this project:

**CONFIG_DB tables.** Each table is owned by exactly one file — a
*file-level* enforcement, finer than most software-engineering
ownership conventions. The granularity is earned by the cost
asymmetry: a wrong field set produces a daemon failure on a different
platform hours later, while one Go file per CONFIG_DB table costs
almost nothing to maintain. Composites call the owning primitives and
merge their ChangeSets.

```
vlan_ops.go        → VLAN, VLAN_MEMBER, VLAN_INTERFACE, SAG_GLOBAL
vrf_ops.go         → VRF, STATIC_ROUTE, BGP_GLOBALS_EVPN_RT
bgp_ops.go         → BGP_GLOBALS, BGP_NEIGHBOR, BGP_NEIGHBOR_AF,
                      BGP_GLOBALS_AF, ROUTE_REDISTRIBUTE, DEVICE_METADATA,
                      BGP_PEER_GROUP, BGP_PEER_GROUP_AF
evpn_ops.go        → VXLAN_TUNNEL, VXLAN_EVPN_NVO, VXLAN_TUNNEL_MAP,
                      SUPPRESS_VLAN_NEIGH, BGP_EVPN_VNI
acl_ops.go         → ACL_TABLE, ACL_RULE
qos_ops.go         → PORT_QOS_MAP, QUEUE, DSCP_TO_TC_MAP, TC_TO_QUEUE_MAP,
                      SCHEDULER, WRED_PROFILE
interface_ops.go   → INTERFACE, PORTCHANNEL_INTERFACE
baseline_ops.go    → LOOPBACK_INTERFACE
portchannel_ops.go → PORTCHANNEL, PORTCHANNEL_MEMBER
intent_ops.go      → NEWTRON_INTENT
service_ops.go     → ROUTE_MAP, PREFIX_SET, COMMUNITY_SET
```

**Specs (network.json, topology.json, platforms.json, nodes/\*.json).**
newtron is the owner — it writes the files and exposes their contents
through `/newtron/v1/networks/...`. Sibling engines (newtlab, newtrun)
and external consumers (newtcon, scripts) reach the data through the
API. Opening the JSON files from another engine — even when they sit
on the same filesystem — is the §27 violation.

**Lab runtime state (LabState, NodeState, LinkState).** newtlab is the
owner. Allocations (SSH ports, console ports, VM PIDs) and link
counters are exposed through `/newtlab/v1/labs/...`. Sibling engines
reach per-node runtime state through that API; reading
`~/.newtlab/labs/<name>/state.json` from another engine is the
violation.

**Test run state (RunState, scenario results).** newtrun is the owner.
Other engines and operators reach the data through `/newtrun/v1/runs/...`.

**Device CONFIG_DB and NEWTRON_INTENT.** The device is the owner of its
own runtime state (§5). newtron reads through its SSH-tunneled Redis
connection; reaching into the device's Redis from any other tool is
the violation.

**The six QoS tables have a second claimant.** `config qos reload` is not
additive: its `_clear_qos()` deletes `PORT_QOS_MAP`, `QUEUE`, `SCHEDULER`,
`DSCP_TO_TC_MAP`, `TC_TO_QUEUE_MAP` and `WRED_PROFILE`, then re-renders them
from the platform template. It and newtron are mutually destructive on these
tables. No brownfield (§5) already decides the winner — the command's rows read
as drift and reconcile removes them — so what remains is a diagnosis problem:
unexplained drift on a device nobody edited by hand, and a platform default
silently reverted. Excluding the tables from drift would remove the symptom and
the protection together.

The wider half is silent. The same command clears `CABLE_LENGTH` and the
`BUFFER_*` family, which newtron neither writes nor validates; they are absent
from its schema and so from drift detection, and their loss surfaces as a
dataplane symptom with no configuration change to point at. A device newtron
manages should not be given QoS through the platform command.

Locality does not grant ownership. The fact that `pkg/newtlab/` can
`fopen("topology.json")` and parse it does not make newtlab a co-owner
— it makes newtlab a second master of an implicit schema, which is
exactly the violation §27 forbids. The fix is the same in every scope:
route consumers through the owner's interface.

**One owner per data object; everyone else calls the owner.** When the
object's shape changes, the change propagates through callers, not
beside them.

---

## 28. File-Level Feature Cohesion

§27 names the owner of a data object. This principle widens the rule to
the feature surrounding it — reads, helpers, types, existence checks.
All code for a feature belongs in one file. `GetVLAN` and `VLANInfo`
belong in `vlan_ops.go` just as much as `CreateVLAN` does.

Three file roles enforce the boundary:

- **`composite.go`** = delivery mechanics only (§10). No CONFIG_DB
  table or key format knowledge.
- **`topology.go`** = provisioning orchestration (§1). Calls config
  functions but never constructs CONFIG_DB keys inline.
- **Each `*_ops.go`** = sole owner of its feature. `service_ops.go`
  in particular hosts `ApplyService`/`RemoveService`, which delegate
  to each owning `*_ops.go` for the per-table entries they need.

**If you want to understand a feature, read one file. If you want to
change a table format, change one file.**

---

## 29. Pure Config Functions — Separate Generation from Orchestration

Universal §29 owns the concept: entry construction is side-effect-free,
which is what lets it run offline (§1) — purity is a requirement, not a
style choice.

In newtron a config function takes identity parameters and CONFIG_DB
state, returns
`[]sonic.Entry`, and do nothing else. Three forms:

- **Package-level functions** for stateless construction:
  `createVlanConfig(vlanID, ...)`, `createVrfConfig(vrfName)`.
- **Node methods** for config-scanning teardown that must read the
  correct device's state (§31): `n.destroyVlanConfig(vlanID)`,
  `n.unbindIpvpnConfig(vrfName)`.
- **Interface methods** for tables where the interface is the subject
  (§30): `i.bindVrf(vrfName)`, `i.assignIpAddress(ipAddr)`.

Operations call these functions and wrap the result:

```go
func (n *Node) CreateVLAN(ctx context.Context, vlanID int, ...) (*ChangeSet, error) {
    return n.op("create-vlan", vlanName, ChangeAdd,
        func(pc *PreconditionChecker) {
            pc.Check(vlanID >= 1 && vlanID <= 4094, "valid VLAN ID",
                fmt.Sprintf("must be 1-4094, got %d", vlanID))
        },
        func() []sonic.Entry { return createVlanConfig(vlanID, opts) },
    )
}
```

The same config function is called by connected operations, the offline
topology provisioner, and delete operations. Change the table
format once; all paths update — because there is only one path.

**Generate entries in pure functions; orchestrate them in operations.**

---

## 30. Respect Abstraction Boundaries

Universal §30 owns the concept: when an abstraction exists, callers
must use it — a path around it carries none of its guarantees, and
works only until the edge case the abstraction was built to prevent.
In newtron:

**Rule 1: If an operation is scoped to an interface, it is a method on
Interface.** `i.bindVrf(vrfName)` not `interfaceVRFConfig(intfName,
vrfName)`. Exception: container membership (VLAN members, PortChannel
members) where the container is the subject.

**Rule 2: Config methods belong to the object they describe.** The
object provides its own identity; callers express intent, not identity.

**Rule 3: Node convenience methods delegate, not duplicate.**
`Node.BindQoS(intfName, ...)` resolves a name to an Interface and
calls `iface.BindQoS(...)`. It never re-implements the operation.

**If an object knows its own identity, callers must not re-supply it.**

---

## 31. Node as Device Isolation Boundary

The Node (§1) is not just the unit of intent — it is the unit of
isolation. Every Node instance owns its own `configDB`, Redis
connection, interface map, and resolved specs. Config-scanning
functions are Node methods, not free functions that take a database
handle — so `n.destroyVrfConfig()` *always* scans the correct device.
A free function requires the caller to pass the right `configDB`; a
Node method makes the wrong device structurally impossible.

```go
iface1, _ := node1.GetInterface("Ethernet0")  // switch1's Ethernet0
iface2, _ := node2.GetInterface("Ethernet0")  // switch2's Ethernet0

cs1, _ := iface1.ApplyService(ctx, "transit", opts)  // scans switch1's configDB
cs2, _ := iface2.ApplyService(ctx, "transit", opts)  // scans switch2's configDB
```

No shared mutable state crosses the Node boundary. A multi-device
orchestrator is purely an iteration concern — loop over Nodes, call
self-contained methods on each.

**Every device-scoped operation is a Node method. Cross-device
coordination belongs in the orchestrator, not in the Node.**

### The device is its own lock coordinator

newtron's lock lives on the device's own Redis — STATE_DB, the
ephemeral state database that clears on reboot. The lock and the data
it protects share the same Redis instance: reachable together or
unreachable together. No external lock service, no split-brain between
lock manager and target device.

STATE_DB is the right home — locks are operational state, not
configuration. A rebooted device has no active sessions; its locks
should not survive the reboot. CONFIG_DB persists across reboots;
STATE_DB does not.

This follows directly from single-device scope (§8). Each device is
its own coordination domain. Two newtron instances targeting different
devices need no mutual awareness. Two targeting the same device
coordinate through that device's Redis. The coordination topology
mirrors the operational topology: per-device, not centralized.

---

## 32. Verb-First, Domain-Intent Naming

Symmetric operations (§15) require that every forward action has a
reverse. If functions are named after infrastructure
(`interfaceBaseConfig`, `vlanSubEntry`), the forward/reverse
relationship is invisible — you can't tell from the name whether
`interfaceBaseConfig(intfName, nil)` creates, deletes, or modifies.
Domain-intent naming makes the symmetry legible:
`i.bindVrf` / `i.unbindVrf`, `createVlanConfig` / `deleteVlanConfig`,
`enableArpSuppression` / `disableArpSuppression`.

**Verbs come first.** The verb vocabulary maps to operational symmetry:
`create`/`delete` for entities, `destroy` for cascading teardown,
`enable`/`disable` for behaviors, `bind`/`unbind` for relationships,
`assign`/`unassign` for values, `generate` for composite production.
Noun-only names are reserved for types and constructors.

**The state-verb class and the naming-time diagnostic are `DESIGN_PRINCIPLES.md`
§32** — some verbs guarantee a state rather than create a record and so have no
paired reverse, and whether you can name the reverse tells you which kind you are
naming. In newtron that class is `setup`/`set` (remediation is reconcile, §16) plus
`ensure`, which names an idempotent guarantee of a mode or state that is not a
discrete created record: a device or daemon mode (`EnsureUnifiedConfigMode`), a
node's intent source (`ensureActuatedIntent`), a lab being deployed (`EnsureTopology`,
which guards the real `DeployTopology`/`DestroyTopology` pair). Apply the diagnostic
the other way to place a `create`: `createBridgeDomain` has a nameable
`destroyBridgeDomain`, so it is a create; `createInterfaceIntent` writes the
interface's identity record — a physical port has no `create` operation of its own —
and has the nameable reverse `destroyInterfaceIntent`, so it too is a create. Using `ensure`
on either would have hidden the create/destroy pair and the §15 symmetry with it.

**Exceptions.** Three categories of identifier may stay noun-form
without a verb prefix:

1. **Types and constructors.** `RunRegistry`, `EventBroker`,
   `NewServer` (where "new" is the Go-idiomatic constructor verb
   but the type name is the substantive content).
2. **Predicates returning bool.** Idiomatically named with `is` /
   `has` / `can` prefix per Go convention: `isDirectory`,
   `HasRequires`. Go stdlib follows the same rule (`os.IsNotExist`,
   `bytes.Equal`).
3. **No-arg accessor methods (getters).** Methods that return a
   field or computed property with no side effects keep the
   property name without a `Get` prefix per Go convention —
   `(*Server).Broker()`, `(*Server).Registry()`,
   `(*Server).Handler()`. Adding `Get` prefixes to fit the
   verb-first rule would fight Go style throughout the codebase.

Action functions — anything that mutates state, performs I/O, or
makes a decision — get verbs always, no exceptions.

**Names describe domain intent.** `i.bindVrf(vrfName)` — a network
engineer understands it without knowing CONFIG_DB table names.
`interfaceBaseConfig(intfName, map[string]string{"vrf_name": vrfName})`
describes what it does to the database, not what it means.

---

## 33. Public API Boundary — Types Express Intent, Not Implementation

`pkg/newtron/` is the public API. `network/`, `node/`, and
`device/sonic/` are internal. All external consumers — the newtron CLI, newtrun,
the newtron engine inside `cmd/newt-server` — import only `pkg/newtron/`.

This boundary exists because the ChangeSet (§11), the Node (§1), and
the device layer (§4) must be free to evolve without breaking
consumers. When newtrun imported internal packages directly, every
internal refactor — a field rename, a method signature change, a type
reorder — broke the orchestrator. The internal and external code were
coupled through types that exposed implementation, not intent.

Public types use domain vocabulary: `RouteNextHop.Address`,
`WriteResult.ChangeCount`. Internal types reflect implementation:
`NextHop.IP`, `ChangeSet.Changes`. The boundary conversion strips
implementation details and maps to domain names.

Five rules:

1. **Orchestrators are API consumers, not insiders.** Extend the API;
   don't bypass it.
2. **Operations accept names; the API resolves specs internally.**
3. **Verification tokens are opaque.** `WriteResult` flows as a
   handle. Callers never inspect internal state.
4. **Write results report outcomes, not internals.**
5. **Public types are domain types, not wrappers.**

The boundary applies uniformly. Every type that crosses it gets a
conversion function — including types whose fields happen to be
identical today. This is operational symmetry (§15) applied to the
type system: every type at a boundary gets boundary treatment, even
if the treatment is trivial today. Simple cases become complex; the
structure must already be in place when they do.

---

## 34. Transparent Transport — The Middle Layer Has No Logic

The Node (§1) and the ChangeSet (§11) are where the guarantees live.
The HTTP transport between them and the caller is a mechanical
translation: decode JSON → construct closure → send to per-device
actor → encode result. No business logic. No typed message structs.
No dispatch tables. Adding a new endpoint requires one handler
function — nothing else changes.

The server serializes access to each device via per-device channels
(§31). SSH connections are reused within an idle timeout. CONFIG_DB is
refreshed every request (§35) — the tunnel is reused; the device state
is never assumed.

**Every layer with logic is a layer that can drift. The transport has
no logic.**

---

## 35. Import Direction, Interface State, and Projection Rebuild

Three structural rules that each prevent a class of silent bug.

### Import direction — dependencies flow one way

`network/` imports `network/node/`, never the reverse. The
`SpecProvider` interface (§7) breaks what would otherwise be a circular
dependency: Network implements it; Node accepts it at creation time.
When you change a Node method, the blast radius is `node/` plus its
callers. When you change a Network method, Node code is provably
untouched — the import direction guarantees it.

### On-demand Interface state — no cached fields

The Interface (§6) has exactly two fields: a parent pointer and the
interface name. All accessors read on demand from the Node's ConfigDB
snapshot. A previous design cached 15 fields — fifteen opportunities
per operation for a mutation to leave stale state behind. The
on-demand design has zero.

### Projection rebuild — fresh state per unit of work

Before every operation, `execute()` calls `RebuildProjection()` which
re-derives the projection from the latest intents. This ensures each
operation sees fresh, authoritative state — not stale cache from a
prior operation. The node's view of the specs is resolved again at the
same point (§7). In actuated mode, the drift guard also fires at this
point, comparing the projection against actual device CONFIG_DB.

This is not transactional isolation. The distributed lock coordinates
newtron instances but cannot prevent external writes. Precondition
checks are advisory safety nets, not guarantees.

---

# Part VIII: Working Conventions

The working conventions that prevent the slow erosion of Parts I–VII.

## 36. Normalize at the Boundary

Content-hashed naming (§25) requires that two code paths computing the
same hash from the same spec get identical results. If one path sees
`"protect-re"` and another sees `"PROTECT_RE"`, the hashes diverge and the
same content yields two different names: `createRoutePolicyConfig` records
one name while teardown looks for another, so nothing is ever cleaned up.
Boundary normalization is the precondition.

newtron normalizes names once, at spec load time: ALL UPPERCASE,
hyphens → underscores, `[A-Z0-9_]` only. After loading, every map key
(`Services["TRANSIT"]`), every cross-reference
(`ServiceSpec.IngressFilter = "PROTECT_RE"`), and every name that flows
into CONFIG_DB key construction is already canonical. Operations code
never calls `NormalizeName()`.

---

## 37. Platform Patching — Fix Bugs, Don't Reinvent Features

newtron is Redis-first (§4). Every workaround that invents a custom
CONFIG_DB table or a parallel code path replaces the community-intended
mechanism with one that community daemons can't see, that breaks across
SONiC upgrades, and that outlives the bug by years.

The test: **does the fix use the same CONFIG_DB signals and perform the
same intended actions?** If yes, it's a valid bug fix. If it introduces
a new table or replaces the community mechanism, it's reinvention.

Valid: `newtron-vni-poll` reads the standard `VRF` table and performs
`vtysh vrf X; vni N`. Same signal, same action, polling instead of
pub/sub.

Invalid: a custom `NEWTRON_VNI` table. Callers write to a non-standard
table. Community daemons never see it. When SONiC fixes the bug, the
custom table remains as permanent debt.

**Patch what's broken; don't build parallel infrastructure around it.**

---

## 38. Observe Behavior, Don't Trust Schemas

Write ordering (§18) exists because SONiC daemons have implicit
dependencies that no schema documents. orchagent silently ignores a
VLAN entry missing `admin_status`. vrfmgrd crashes if VRF arrives
before its VLAN interface. frrcfgd processes BGP entries only at
startup, not runtime. The gap between what the schema permits and what
the system does is where the hardest bugs live.

Before implementing a SONiC feature:

1. **Find the SONiC CLI path.** Read the SONiC CLI source for tables, fields, order.
2. **Run it on a real device.** Configure via the SONiC CLI. Capture CONFIG_DB.
3. **Read the daemon source.** Understand processing order and APP_DB output.
4. **Implement.** Same entries, same order.
5. **Test in isolation.** Focused suite before composite integration.

**Schema tells you what's valid. Behavior tells you what works.**

---

## 39. One Mechanism Per Capability

§27 says every data object has one owner. This principle says every
mechanism has one implementation. A mechanism is a *how* — the
SSH-tunneled Redis connection, the ChangeSet representation, the
unified-config-mode detection, the schema validation. Each is
implemented once and consumed wherever it's needed.

A mechanism reimplemented in two places diverges. The second
implementation begins as a faithful port and then evolves
independently, picking up local bug fixes the first never receives.
Tests that pass against the second pass against a different mechanism
than the production system runs. The drift is structural — neither
side is wrong, they are simply two different things that share a name.

In this project: the SSH tunnel is built in `pkg/newtron/device/sonic`
once; consumers reuse it. The ChangeSet vocabulary
(`ChangeSet.Changes`, `DriftEntry`) lives in `pkg/newtron/device/sonic`
once; consumers serialize and deserialize it but never re-define it.
Schema validation lives in `pkg/newtron/device/sonic/schema.go` once;
every write path consults the same table.

For data ownership across programs, see §27 ("Single Owner Per Data
Object"). Mechanisms are reused; data has one master.

---

## 40. Greenfield — Backwards Compatibility Is a Non-Goal

newtron has no installed base. When a format or API changes, change it
everywhere in one commit. No compatibility shims, no deprecated
aliases, no dual-format detection. `newtron init` scrubs factory
state once; after init, no operation checks for legacy formats.

**Write code for the system as it is today, not as it was yesterday.**

Two exceptions, narrowly scoped:

1. **SONiC releases.** SONiC platforms change schemas and daemon
   behavior between releases. newtron must support multiple
   releases — this is multi-platform support (§41), not backwards
   compatibility.

2. **External HTTP API contracts.** Each engine's HTTP surface
   carries a `/<service>/v1/` version segment on its routes
   (`/newtron/v1/...`, `/newtrun/v1/...`, `/newtlab/v1/...`). The
   version is *the* breaking-change escape hatch for external
   consumers: when the wire shape changes incompatibly,
   `/<service>/v2/` ships alongside `/<service>/v1/` so a browser
   frontend (newtcon) or operator script does not break in lockstep
   with a server upgrade. Each engine is at its own independent
   version — newtron `v1` and newtrun `v2` can coexist.

   Inside the binary, this is still §40: one current version, no
   compatibility shims, no aliases. The `/<service>/v1/` segment is the
   *only* concession. Internal callers (the Go client packages in
   this repo) update in the same commit as the engine.

   Internal HTTP APIs (server-to-server within one process, or RPC
   between binaries that ship as a coordinated set) do not need the
   version segment — §40's "change it everywhere" rule applies.

## 41. Multi-Version Readiness — Version Differences as Data, Not Code

Version differences should be **data** — schema deltas, capability
tables, field mappings — consumed by the same code path. Pure config
functions (§29) that take a version-keyed schema table produce
version-correct entries without branching.

Three boundaries make this possible: all Redis through Device (§4),
all operations through Node (§31), all entry construction in pure
functions (§29). These boundaries exist for other good reasons. This
principle says: **do not erode them.** The seams that make
multi-version possible are the same seams that make the architecture
clean.

---

## 42. Testing Discipline

Drift detection (§2) and verification (§14) depend on observing
device state after daemons have processed CONFIG_DB entries. SONiC's
asynchronous daemons make this observation unreliable without
discipline.

### Verification must not pass vacuously

A check that finds zero items must **fail**, not pass. Zero results
means the daemon hasn't processed entries yet — not that all checks
passed.

```go
// WRONG — passes when results is empty
for _, hc := range results {
    if hc.Status != "pass" { return false }
}
return true

// CORRECT
if len(results) == 0 { return false }
for _, hc := range results {
    if hc.Status != "pass" { return false }
}
return true
```

### Convergence budget

Each CONFIG_DB entry extends the post-provisioning convergence window.
Before adding a new entry type, count entries per service × per
interface × per device. If the total exceeds test timing margins,
increase preemptively.

Always start tests on a freshly deployed topology. Prior state
corrupts the convergence baseline — the same vacuous-truth problem
from a different angle.

## 43. Intent DAG — Structural Dependencies Replace Scanning

A VLAN has members. An ACL has rules. A VRF has routes and interfaces. A
PortChannel has bonded ports. These parent-child relationships are knowable
at the moment the child is created. The information exists; the question is
where it lives.

Before the DAG, it lived nowhere persistent. `DeleteVLAN` would scan
CONFIG_DB for `VLAN_MEMBER` entries. `DependencyChecker` would scan CONFIG_DB
tables to count remaining consumers of a VRF or ACL. Reconstruction would
consult a `stepPriority` map to determine operation ordering. Each mechanism
reimplemented the same structural knowledge — which resources depend on
which — in a different form, in a different file, with different failure modes.

The intent DAG makes these relationships first-class. Every `NEWTRON_INTENT`
record carries two fields: `_parents` (what I depend on) and `_children`
(what depends on me). When an interface joins VLAN 100, its `writeIntent`
call declares `vlan|100` as a parent. The VLAN's `_children` field grows to
include the interface automatically — as a side effect of `writeIntent`, not
through a separate tracking mechanism. When the interface leaves,
`deleteIntent` removes it from the VLAN's `_children`. The VLAN never
participates in either decision.

From these two fields, three capabilities follow mechanically:

**Creation ordering** is enforced by invariant I4: `writeIntent` refuses if a
declared parent does not exist. An interface cannot join a VLAN that hasn't
been created. A QoS binding cannot be applied to an interface that has no
intent. No precondition check code is needed — the invariant is checked once,
in `writeIntent`, for every resource type.

**Deletion ordering** is enforced by invariant I5: `deleteIntent` refuses if
`_children` is non-empty. A VLAN cannot be deleted while interfaces are
members. An ACL cannot be deleted while rules or bindings exist. No
`DependencyChecker` scan is needed — the answer is in the record.

**Reconstruction ordering** is a topological sort of the DAG. Parents before
children, deterministic within each level. The `stepPriority` map — a
manually maintained table mapping operation types to numeric priorities —
becomes redundant. When a new operation type is added, its reconstruction
order is determined by its parents, not by a number someone remembers to
update.

Children declare parents; parents are passive. A child's `writeIntent`
registers with parents. A child's `deleteIntent` deregisters from parents.
Parents never write to children. This makes relationship maintenance
unidirectional and eliminates the coordination problem of bidirectional
updates across independent operations.

**Cascade deletes do not exist.** `deleteIntent` on a parent with children
fails. The caller must remove children explicitly, in the correct order,
using each child's own reverse method. Cascade deletes would require the
parent to know how to tear down each child type, violating single
responsibility and creating a second code path for every teardown operation.

**`Reconcile()` bypasses the DAG.** Reconcile replaces the entire
CONFIG_DB atomically (via `ReplaceAll()`) — including all intent records.
It does not call `deleteIntent` or check `_children`. The abstract Node
that builds the projection runs operations in order, accumulating fresh
intent records with correct DAG links.

---

## 44. Kind-Prefixed Intent Keys

`NEWTRON_INTENT` is a single flat Redis hash namespace. CONFIG_DB tables carry
their type in the table name — `VLAN`, `VRF`, `ACL_TABLE` — but intent keys
share one table. The question every piece of code that processes intent keys
must answer: what kind of resource does this key represent?

Without a convention, the answer requires heuristics. Does `Ethernet0|qos`
start with a kind prefix or an interface name? Is `CUSTOMER` a VRF name or
an ACL name? Code that parses intent keys devolves into
`if looksLikeInterfaceName(key)` branches — each one a special case that
invites more special cases.

The kind prefix eliminates the question. Every intent key follows
`kind|identity`:

```
device                        kind=device  (singleton)
vlan|100                      kind=vlan    identity=100
interface|Ethernet0           kind=interface  identity=Ethernet0
interface|Ethernet0|qos       kind=interface  identity=Ethernet0|qos
acl|EDGE_IN|RULE_10           kind=acl     identity=EDGE_IN|RULE_10
```

The kind is always the first segment before the first `|`.
`strings.SplitN(key, "|", 2)` extracts `[kind, rest]` for every key in the
table. No regex, no name-detection heuristics, no special cases.

This enables kind-based filtering (`newtron intent tree switch1 vlan`),
self-describing keys (reading `interface|Ethernet0|qos` tells you what it is
without external knowledge), and uniform parsing across tree walks, health
checks, reconstruction, and orphan detection.

The convention is consistent with the naming rules in §36:
CONFIG_DB tables carry the type in the table name, so keys don't repeat it.
`NEWTRON_INTENT` has one table for all types — therefore the key must carry
the type.

**Every intent key starts with its kind. No exceptions.**

---

## 45. Multi-Parent Rendering in Tree Display

Some sub-resources have multiple parents. An ACL binding
(`interface|Ethernet0|acl|ingress`) depends on both the interface and the ACL
table — neither can be deleted while the binding exists. The binding is a
child of both parents simultaneously in the DAG.

When displaying the DAG as a tree, a child with a different kind than its
display parent is rendered as a leaf — its own children are shown only in its
own subtree. The VLAN's tree shows its member interfaces as leaves; the
interface's tree shows its full sub-resource hierarchy. This prevents
redundant subtree expansion without losing information — query the child
directly to see its full story.

The rule: **render as a leaf when the child's kind differs from the parent
being displayed.** Cross-kind edges are reference edges for DAG enforcement
purposes, not containment edges for display purposes.

---

## 46. HTTP API Boundary — Wire Shape Mirrors Canonical Types

The boundary between an HTTP API and its consumers is a typing
surface. Every choice about that boundary's shape is a choice about
how much of the system's internal vocabulary survives the wire. A
canonical type serialized directly arrives with all its structure
intact; a summary derived from that type arrives with the structure
collapsed into a narrower form. Consumers of the summary either
accept the collapse or do work to undo it — parsing strings,
stitching across endpoints, dereferencing handles. Work the system
already did internally is paid for a second time at the consumer,
fragilely, against a representation that is one revision behind the
type the implementation actually uses.

newtron's HTTP API exposes its canonical in-memory types directly.
`ChangeSet.Changes` (§11), the typed `Projection` produced by
`ExportEntries` (§1, §21), `[]DriftEntry` from `DiffConfigDB`,
`Intent` records, `RouteEntry` — each is serialized to the wire in
the same shape it has in memory. Derived or summary forms — free-text
previews, counts, table-name-to-count maps — exist as additions
*alongside* the canonical form, never as the sole representation.

This principle is the HTTP-layer extension of §11 ("The ChangeSet Is
the Universal Contract"). §11 binds the implementation to one
canonical representation; §46 binds the wire to expose that same
representation. It is the API-boundary extension of §33 ("Public API
Boundary — Types Express Intent, Not Implementation"). §33 ensures
public types speak domain vocabulary; §46 ensures the wire faithfully
serializes the canonical types those public types govern. There is no
tension: §33 governs type *identity* (internal vs public), §46
governs wire *shape* (canonical vs summary). The public type and the
wire form are the same JSON; the boundary at §33 maps internal field
names to public field names, and §46 forbids transforming that shape
into a summary or handle.

Four rules:

1. **Canonical first, summary second.** If a typed primitive exists
   internally (ChangeSet, Projection, DriftEntry, Intent, RouteEntry),
   the HTTP response exposes it directly. Any summary (free-text
   rendering, a count, a table-name-to-count map) is provided
   *alongside*, not *instead of*, the canonical form.

2. **No opaque handles.** A handle to internal state is paired with a
   `GET` endpoint that returns the handle's typed contents. A handle
   whose typed contents cannot be read is a black box at the wire —
   exactly what §11 and §1 reject internally.

3. **One typed diff vocabulary.** `DriftEntry` is the canonical
   entry-level delta. Every endpoint that returns a diff (drift,
   preview, projection before-vs-after, service slice) returns
   `[]DriftEntry`, not a parallel diff type. §11's
   single-representation rule applies to wire as well as memory.

4. **Wire shape mirrors in-memory shape.** The JSON tags on the public
   types and the JSON output of HTTP responses are the same. Consumers
   reason about the canonical types newtron itself reasons about — no
   parsing strings, no stitching across endpoints to reconstruct what
   is one internal object, no opaque handles.

**The litmus test for any HTTP response:** "Could a consumer
reconstruct this from a typed primitive newtron has internally?" If
yes, the endpoint exposes the typed primitive directly. If consumers
must parse strings, stitch across endpoints, or work with opaque
handles, the principle is violated and the response shape changes.

Summary forms — the `Preview` free-text rendering on `WriteResult`,
table-name-to-count maps on composite responses, the `/topology/nodes`
device-names list — are additions alongside the canonical types they
summarize. Where they currently exist without the canonical form
alongside, the principle is violated; the violation is closed by
adding the canonical type to the response, not by removing the
summary. Both forms remain available — the summary for CLI rendering
and low-bandwidth consumers, the canonical for everything else.

---

## 47. CONFIG_DB Composite Key Is the Identity

A CONFIG_DB row's Redis hash key — `ACL_RULE|EDGE_IN|RULE_10`,
`STATIC_ROUTE|Vrf_CUST1|10.0.0.0/24`, `BGP_NEIGHBOR|default|10.1.0.1` —
is what makes that row distinguishable from every other row in the
table. The key composition is the row's identity. Nothing else is.

An API verb that calls itself `update-X` while changing any part of
the key isn't updating — it's deleting one row and creating another.
SAI sees a delete on the old key and a create on the new one. The
dataplane sees whatever the protocol layer does when its anchor
changes: a BGP session bounce when the BGP_NEIGHBOR key's IP changes;
a FIB gap when the STATIC_ROUTE prefix changes; an ACL match-set
transient when the ACL_RULE name changes. The verb's name hides this.
The operator forms a wrong mental model of what's happening. The
audit log says "update" when the device experienced "remove + add."

The principle is small. Three rules:

1. **`update-X` preserves the key.** The request body carries the
   full composite key as identification. It modifies only fields —
   and is delivered in place, not as a delete-and-recreate of the same
   key (§48). Key components are immutable through `update-X`.

2. **Key changes are remove + add.** Renaming, renumbering,
   relocating, re-IP'ing — all of these change identity. Package them
   under `remove-X` + `add-X`. The protocol-layer cost (session
   bounce, forwarding gap, match-set churn) is honest about what's
   happening.

3. **No invented identity.** If the schema permits two rows to
   coexist (because they don't collide on the key), don't invent
   additional uniqueness constraints in the API. CONFIG_DB allows
   two ACL_RULE rows with the same PRIORITY (different rule_names).
   Priority is a field. The verb shape must accept that.

The schema file is the contract. `pkg/newtron/device/sonic/schema.go`
declares `KeyPattern` for every table — that pattern is the identity
model. New verbs read it before claiming what's mutable.

**The CONFIG_DB key is the identity. An update verb that changes it
isn't updating — it's deleting one row and creating another.**

---

## 48. In-Place Update Is Delivered In Place

The concept is `DESIGN_PRINCIPLES.md` §43: to a consumer that reacts to every
state transition, an in-place edit and a remove-then-add are different
operations even when their final states are identical, so the caller — not
the delivery layer — declares which one it means. In newtron the consumers
are SONiC daemons, and the transition they watch is **key presence**: a
daemon re-reads a CONFIG_DB key on every keyspace notification and tears
down when the key is absent.

§47 makes `update-*` preserve the composite key in the request; this
principle makes the delivery preserve it on the wire. A whole-row
`DEL`+`HSET` of the same key leaves a window where the key is gone, and a
daemon that reads in that window tears down: frrcfgd issues `no neighbor`
(a BGP session flap), fpmsyncd opens a FIB gap, aclorch a filter window —
though only a field changed. RCA-048 measured it: hitless on an idle device,
a reliable flap on a fresh session — a race, not a guarantee.

The two deliveries, by intent:

1. **`update-*` delivers via `cs.Replace`** — a field diff against the
   projection's current row: `HSET` the changed/added fields, `HDEL` the
   removed ones, never `DEL` the key. No delete window exists, so
   hitlessness is structural. The diff also leaves unchanged sibling rows
   (e.g. `BGP_NEIGHBOR_AF`) untouched — a full re-create resets AFI/SAFI
   negotiation even when delivered atomically.

2. **`RefreshService` keeps `cs.Deletes`+`cs.Adds`** — the daemon must
   observe the DELETE to drop its internal state before the rebuild (§11's
   teardown-replace). Stripping that delete strands daemon state.

3. **No apply-layer heuristic may collapse them.** Batching every same-key
   `DEL`+`ADD` into `MULTI`/`EXEC` closes the window but silently makes
   `RefreshService` hitless — the delete the daemon needed to see is never
   observable. The intent lives in the caller's verb, `cs.Replace` versus
   `cs.Deletes`+`cs.Adds`, not in the mechanism.

The projection owes the device the same semantics. `render` applies a
ChangeSet to the in-memory projection, and a modify there must mirror the
`HSET` it will become on the wire: **merge the changed fields into the
existing row, never rebuild the row from the entry alone.** A typed
hydrator reconstructs its struct from the fields it is handed, so feeding
it a partial modify drops every field the modify omits — the projection
then holds less than the device will, and the next drift read reports a
divergence nobody caused. The hash-merge hydrators were already immune;
the typed ones were not, which is why the rule has to be stated rather
than left to the hydrator's shape. Teardown keeps its own semantics here
too: `cs.Replace` deletes the projection row before applying, because the
row must become exactly the new fields.

Litmus: if an `update-*` ever emits a `DEL` of the key it is updating, it
has become a teardown — deliver it with `cs.Replace`, or rename it
remove + add. And if a partial modify ever leaves the projection holding
fewer fields than the device, the projection has stopped being a model of
the device.

---

## 49. An Invariant Declares Its Enforcement

The concept is `DESIGN_PRINCIPLES.md` §44: enforcement comes in three classes
— construction, machine, prose — and prose is debt because diff-scoped review
cannot see dormant violations. In newtron the ledger is this document itself:
the **Enforcement** column of the summary table names each principle's class,
and for machine-enforced rows, the checker. `pkg/conformance` verifies the
ledger — a row claiming machine enforcement whose named checker does not
exist fails `go test`.

`pkg/conformance` is the governance sweep: the read path that checks the
stock, not just the diffs. Its residents — the principles crosswalk, the
verb-pair sweep, the recorded-param claiming sweep — are the codebase's
drift detection against its own rules, in exactly the sense the drift guard
is the device's.

The precedent that motivated the principle is measurable in this repository:
`TestAPICompleteness` (machine) caught a missing method registration on the
run that introduced it, while §24 write/read symmetry (prose at the time)
let a health-check gap sit undetected in dormant code for months — same
class of invariant, opposite enforcement, opposite outcome. The round-trip
checklist graduated the same way: four steps of prose in CLAUDE.md became
the op registry's manifest plus `TestOpRoundTrip`, and the checklist was
deleted.

Litmus: when a document says "when adding X, remember to Y," ask what fails
if the reader forgets. If the answer is "nothing, until it matters," that is
prose debt — file it, or better, mechanize it.

---

# Tensions and Resolutions

A coherent system of principles is not a system without tensions.
Several principles pull in different directions. None are contradictions
— but a reader who encounters one principle without understanding its
boundary with another will misapply it. These tensions are worth naming.

### Intent vs reality and provisioning

§5 establishes that the intent DB is the authority after application.
`Reconcile()` is the operation where the full projection replaces device
CONFIG_DB wholesale. The resolution: `Reconcile()` is first-class — not
an exception, but newtron's native recovery mechanism. Provisioning is
the initial reconcile. Post-provision reconcile fixes drift. Both use
the same code path: rebuild projection from intents, deliver via
`ReplaceAll()`.

### Fail-closed schema and extensibility

§13's fail-closed schema means unknown tables and fields are errors.
This creates friction when adding new CONFIG_DB tables — the developer
must update `schema.go` before any write works. The friction is
intentional. Adding a CONFIG_DB table is a significant act — it changes
what newtron writes to devices — and should require the developer to
also declare the constraints. The cost is a few minutes per table; the
benefit is catching field-name typos at write time instead of
investigating daemon logs at 2 AM.

### Single owner and composite operations

§27 says one file owns each table. But composite operations like
`ApplyService` touch a dozen tables. Composites don't own tables — they
*call* the owning functions and merge the results. `ApplyService` in
`service_ops.go` calls `createVlanConfig()`, `createVrfConfig()`,
`i.bindVrf()`. It never constructs a VLAN entry inline. The ownership
is preserved through composition, not violated by it.

### Mechanical reversal vs domain reversal

The ChangeSet (§11) records every mutation, which might suggest
mechanical reversal — "just undo the ChangeSet." But §15 insists that
only domain-level reverse operations are safe, because of shared
resources. The ChangeSet serves verification and preview — "did the
write land?" and "what will change?" — not reversal. Reversal uses
domain operations (`RemoveService`, `DeleteVLAN`) that understand
sharing context. Conflating them would be unsafe.

### Coexistence and baseline prerequisites

§5 says newtron owns the device's CONFIG_DB. It also says baseline
prerequisites are non-negotiable. The resolution: the baseline is a
precondition, not an ongoing constraint. `newtron init` establishes it
once. After that, the drift guard watches only the tables newtron owns
(§5), so a co-resident writer touching tables it never authors is
outside the guard's view — tolerated because it is invisible, not
accommodated as a feature. A writer that edits an owned table is drift
and blocks the next write; one that disables unified mode or changes the
baseline itself breaks the precondition newtron requires.

### Reconstruction and device state

§21 reconstructs expected state from current specs. §5 says the intent
DB is the authority. The resolution: these are the same thing viewed
from different angles. §5 says "the projection (from intent replay) is
the expected CONFIG_DB state." §21 says "the projection is derivable
from specs + intent records." The first governs how operations behave
(check preconditions against the projection). The second enables drift
detection (compare the projection against actual device CONFIG_DB). They
reinforce each other.

An honest edge case: if specs change after provisioning — a new VLAN
range, a different route policy, an updated QoS profile —
reconstruction produces the *new* expected state while the device still
has the *old* applied state. A two-way comparison (expected vs actual)
would flag this as drift, but the device hasn't drifted — the specs
evolved. Separating the two causes needs three states, and the device
carries two. `RebuildProjection` replays each intent through *current*
specs and `writeIntent` replaces the record wholesale, so a record's
spec-derived params hold what the specs said at the last rebuild, not
what was delivered — the record tracks the specs, not the device. So the
gap is data, not a missing comparison: a three-way diff written against
today's records would report whichever derived values happen to be
recomputed. newtron today reports drift without separating the two
causes, and treats a spec edit the same as a CONFIG_DB edit — it freezes
writes rather than treating the spec change as a pending refresh.
`newtron/spec-diff-design.md` carries the justification, why replay
cannot produce the applied state, the three candidate designs — a
spec-directory digest that answers per device, a digest of each intent's
inputs that answers per operation, and applied values stamped at delivery
that answer per field — and the trigger agreed for building one.

### Bounded footprint and rollback history

§23 says CONFIG_DB cost must not grow with time. The intent DB honors
this directly: one record per resource, updated in place, so a device
that has run 50,000 operations carries the same footprint as one that
has run 11. A rollback history would have to honor the same rule — a
fixed cap, not a count that climbs with operations — which is why
`NEWTRON_HISTORY` is reserved as a bounded, drift-excluded table rather
than an open-ended log. That history is not written today; the bound is
a constraint on the design, not yet an enforced mechanism.

### Greenfield and multi-version

§40 says no backwards compatibility. §41 says support multiple SONiC
releases. §40 applies to newtron's own code (types, APIs, key schemas).
§41 applies to the SONiC platform underneath. Supporting 202411 and
202505 is multi-platform support, like a compiler targeting multiple
architectures. There is no "old newtron format" to maintain — only
multiple current SONiC schemas to produce.

### Thesis vs delivery framing

§1 makes the Node — expected state recomputed on demand, never
stored — the central concept. §10 says delivery is what newtron
treats as "the problem." A reader can fairly ask why, if projection
and device CONFIG_DB are meant to agree, so much of this document is
machinery for their disagreement — the drift guard, reconcile,
settling checks. The resolution: delivery is the *externally visible*
promise; the Node is the *architectural mechanism* that keeps it; and
the disagreement machinery is what keeping it costs on daemons and
hardware that never promised to cooperate. A newtron that asserted
the agreement and shipped no guard would be synchronizing by hope.
One code path makes delivery guarantees structural rather than
aspirational; the guard makes the agreement honest rather than
assumed.

---

# Summary

Legend, with the test each label has to pass: **C** = conviction — a choice specific to
this project that a competent engineer could reasonably make differently · **P** =
established practice newtron subscribes to — if the pattern has a name outside newtron,
it is P, however specific its application here · **S** = style preference — could go the
other way with no functional consequence.

The Universal § column is a mapping, not a bijection: one universal principle may be
the concept behind several newtron ones (its §34, Structural Guardrails, bundles the
five rules newtron states as §34, §35 and §39). Where a universal principle and its
newtron counterparts are the same claim, their labels agree.

| # | Principle | One-Line Rule | | Enforcement | Universal § |
|---|-----------|---------------|-|-------------|-------------|
| 1 | The Node — intent and reality in one object | Expected state has one representation, recomputed per operation from specs or NEWTRON_INTENT; the Node is that type | C | construction | §1 |
| 2 | Three properties of one code path | Delivery, offline provisioning, and drift detection are structural consequences, not independent features | C | construction | §2 |
| 3 | The enforcement contract | Per-feature reliability doesn't scale; make reliability a property of the pipeline | P | construction | §3 |
| 4 | SONiC is a database | Every layer of indirection between tool and system is a layer where information is lost | C | prose | §4 |
| 5 | Specs are intent; intent DB is authority | The intent DB is the primary state after application; the projection (from intent replay) is the expected CONFIG_DB; newtron requires its baseline | C | construction | §5 |
| 6 | Interface is the point of service | What you bind services to becomes your unit of lifecycle, state, and failure | C | prose | §6 |
| 7 | Network-scoped definition, device-scoped execution | Define once at the broadest scope; the two lifecycles must not be coupled | C | machine: loader.go | §7 |
| 8 | Scope boundaries | The system operates per-device; mixing abstraction levels entangles failure domains | C | prose | §8 |
| 9 | The opinion is in the pattern | newtron constrains the building blocks, not the building | C | prose | §9 |
| 10 | Delivery over generation | Generation is solved; delivery — validate, apply in order, verify, reverse — is not | C | construction | §10 |
| 11 | The ChangeSet is universal | Three representations of "what this operation does" will diverge; one representation cannot | C | construction | §11 |
| 12 | Dry-run as first-class | The constraint that makes preview safe is the same one that makes offline provisioning possible | P | construction | §12 |
| 13 | Prevent bad writes | A bad write that lands is already damage; prevent it before it reaches the device | P | machine: schema.go | §13 |
| 14 | Verify writes, observe the rest | Assert what you know (your own writes); observe what you don't (the network); return data, not judgments | C | construction | §14 |
| 15 | Symmetric operations | A config database without reverse operations only accumulates; never enter a state you can't recover from; use structural proof (the projection either matches the device or it doesn't) over heuristic detection (staleness timers) | P | machine: TestOpRegistrySanity, TestOpInverseWireRoute | §15 |
| 16 | Verb vocabulary | The leading verb is a lifecycle contract: `setup-*` = no reverse, `create-*` = `delete-*`, `bind-*` = `unbind-*` | S | prose | §16 |
| 17 | Operation granularity | An operation is the smallest unit that leaves the device in a consistent, independently useful state | C | prose | §17 |
| 18 | Write ordering and daemon settling | The database is flat but its consumers are not; config functions encode dependency order in the slice | P | construction | §18 |
| 19 | Unified intent model | One record structure for all managed resources — operation, name, params, state lifecycle; the Node intermediates all intent | C | construction | §19 |
| 20 | On-device intent sufficiency | The device carries enough intent (intent records) to reconstruct expected state; intent record design must serve both teardown and reconstruction | C | machine: TestOpRoundTrip | §20 |
| 21 | Reconstruct, don't record | Derive expected state from authoritative sources (specs + intent records); CONFIG_DB is for intent, not history | C | construction | §21 |
| 22 | Dual-purpose intent | User params for reconstruction (re-derive from current specs); resolved params for teardown (self-sufficient, spec-independent) | C | machine: TestOpRoundTrip, TestRecordedParamsClaimed | §22 |
| 23 | Bounded device footprint | CONFIG_DB cost must be proportional to infrastructure or bounded by a constant, never proportional to operations over time | P | prose | §23 |
| 24 | Policy vs infrastructure | Shared objects outlive their members; whether a change builds a new version or edits one in place is a separate judgement, not a property of the category | P | prose | §24 |
| 25 | Content-hashed naming | Rewriting a composed rule in place enforces rules nobody wrote; build the replacement and switch members to it, which needs a name derived from content | P | construction | §25 |
| 26 | BGP peer groups | N individual updates scale linearly; BGP's native template mechanism makes it O(1) | P | construction | §26 |
| 27 | Single-owner tables | If one file owns a table, inconsistency is structurally impossible | P | prose | §27 |
| 28 | File-level cohesion | Organize by feature, not by layer — a feature scattered across files is a reconstruction, not a location | S | prose | §28 |
| 29 | Pure config functions | Generate entries in pure functions; orchestrate them in operations | P | prose | §29 |
| 30 | Respect abstraction boundaries | An abstraction that exists but is not used is worse than no abstraction at all | P | prose | §30 |
| 31 | Node as isolation boundary | The most dangerous multi-device bugs are operations that silently target the wrong device | P | construction | §31 |
| 32 | Verb-first, domain-intent naming | Systems absorb infrastructure vocabulary; name things after the domain, not the database | S | prose | §32 |
| 33 | Public API boundary | Every internal refactor broke the orchestrator — until the type boundary separated intent from implementation; a boundary justified by one type applies uniformly to all | P | machine: TestAPICompleteness | §33 |
| 34 | Transparent transport | Optimize where the bottleneck is; everything else should be as thin as possible | P | prose | §34 |
| 35 | Import direction, interface state, projection rebuild | Three principles that each prevent a specific class of silent bug | P | construction | §34 |
| 36 | Normalize at the boundary | Normalize once at system boundaries; trust canonical form inside | P | construction | §35 |
| 37 | Platform patching | Patch what's broken using the same signals and actions; don't build parallel infrastructure | C | prose | §36 |
| 38 | Observe behavior, don't trust schemas | Schema tells you what's valid; behavior tells you what works; only observation reveals both | P | prose | §37 |
| 39 | DRY across programs | Every capability exists in exactly one place, even across program boundaries | P | prose | §34 |
| 40 | Greenfield | Write code for the system as it is today, not as it was yesterday | C | prose | §38 |
| 41 | Multi-version readiness | Version differences should be data, not code; preserve the seams that make this possible | C | prose | §39 |
| 42 | Testing discipline | Verification must not pass vacuously; convergence budget scales with entry count | P | prose | §40 |
| 43 | Intent DAG — structural dependencies replace scanning | Declare parents at creation; the DAG enforces ordering, prevents premature deletion, and sorts reconstruction — without scanning | C | construction | — |
| 44 | Kind-prefixed intent keys | Every intent key starts with its kind (`vlan\|100`, `interface\|Ethernet0`); no heuristics, no special cases | C | construction | — |
| 45 | Multi-parent rendering | A child with multiple parents renders as a leaf under each parent; query the child directly to see its full subtree | C | construction | — |
| 46 | HTTP API boundary — wire shape mirrors canonical types | Serialize the canonical type, not a summary; the public type and the wire form are the same JSON | C | prose | §41 |
| 47 | CONFIG_DB composite key is the identity | Whatever makes the row's Redis key distinguishable is identity; `update-X` preserves it, key changes are remove + add | P | machine: device_ops_test.go | §42 |
| 48 | In-place update is delivered in place | To a daemon that re-reads on each notification, an edit and a remove+add differ; `update-X` uses a field diff (never DEL the key), teardown keeps DEL+ADD; the caller declares which | P | machine: device_ops_test.go | §43 |
| 49 | An invariant declares its enforcement | The Enforcement column is the ledger; machine rows name their checker and pkg/conformance verifies it exists; prose is tracked debt | C | machine: TestPrinciplesCrosswalk, TestEnforcementLedger | §44 |
