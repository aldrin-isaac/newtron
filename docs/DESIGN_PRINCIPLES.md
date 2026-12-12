# Automation Design Principles for Open Networks

Networks have been automated for decades, and the automation keeps
failing in the same way. Not catastrophically — erosively. Template
engines push configs that may or may not match what the device actually
has. Desired-state reconcilers maintain intent in one system and read
reality from another, and the distance between them is where every hard
bug lives. Device CLI scrapers parse output that changes between releases and
breaks silently. Ansible playbooks return success without verifying that
writes landed. Terraform state files diverge from reality after a crash
and require manual surgery to recover.

The tools are different. The failure mode is the same. Look at where
each one keeps what it knows: Terraform in a state file, the
reconciler in its own database, the scraper in whatever it parsed
last time. All of it is notes kept in the middle — between the
operator's intent and the device — maintained by separate code,
synchronized by hope, describing both ends and belonging to neither.
The device changes and the notes don't hear about it. The notes
survive a crash wrong and nobody notices. And the writes go out
open-loop: push, report success, never read back. Nothing in these
systems is ever forced to look at the actual device — not before
acting, not after. So error doesn't announce itself. It accumulates
quietly in the gap between the notes and the machine, and you meet it
during an outage.

These are principles for building something different: the software
behind a software-driven network. Not scripts that push configs to
switches, but software that embodies how the network should be built,
ensures each device is programmed correctly, tracks what has been done,
and can show, entry by entry and at any time, where the device
agrees with intent and where it does not.

The platform is SONiC — the open-source network operating system that
runs on white-box switches from dozens of vendors. SONiC is unusual:
its entire device configuration lives in a Redis database called
CONFIG_DB. Every VLAN, every BGP session, every interface binding is a
Redis hash. SONiC daemons subscribe to keyspace notifications on these
hashes and program the forwarding ASIC in response. To configure a
SONiC device is to write Redis entries in the correct format, in the
correct order, and verify that the daemons downstream acted on them
correctly. This is both SONiC's power — any tool that can talk Redis
can configure the switch — and its danger: Redis accepts anything,
validates nothing, and the consequences of a bad write surface minutes
later in a daemon log, a silent packet drop, or an unrecoverable state.
And because CONFIG_DB is just Redis, applications can also store their
own data alongside SONiC's tables — intent records, operational
metadata, anything that benefits from living on the device itself
rather than in an external store.

The solution has two parts, and both are about memory.

First: the system keeps no notes. Nothing between the spec and the
device is ever stored. What a device should look like is computed
fresh before every operation and thrown away after — one piece of
code doing the computing either way. Built from spec files, it is the
expected state of a device that doesn't exist yet; built from the
records on a live device, it is the expected state of one that does.
The Node is that one piece of code — same type, same methods, same
preconditions, same validation, whichever end it starts from. A
projection that is never stored can't go stale. And from this one
decision — one object, one code path, three initializations —
delivery guarantees, offline provisioning, drift detection, and crash
recovery follow as structural consequences rather than independent
features.

Second: the one record that has to be durable — what was actually
applied, and why — lives on the device itself. Every operation puts
its intent record and the configuration it produces in a single change
set, delivered to one database on the device it configured, and the
record is written first — so configuration never lands without the
receipt that explains it. There is no store in the middle for the
record to drift away into: no state file about the device, just the
device, carrying its own receipt.

That leaves two durable things in the world: the spec — what you
want — and the device — what is, plus the receipt for what was done.
Everything in between is recomputed on demand, and the loop between
the two ends runs on every operation, not on a schedule: rebuild the
expected state by replaying the receipts through the current specs,
read the device, compare. The guard stops on any divergence between the
two — and today it cannot tell you which of two kinds you have. The
device may have moved on its own: a daemon that ignored a write, a
by-hand fix at 3am, a crash between write and confirm, a bug in this
system's own code. Or the intent moved: an operator edited a spec, so
the rebuilt expectation no longer matches a device still faithfully at
its last-applied state — and the guard freezes writes to every device
using that spec until each is reconciled. Both surface as drift, and the
guard blocks on both — it cannot tell them apart, so editing a spec
freezes writes as though someone had edited the device (§21). Either way
the guard will not write onto a device that no longer matches the current
expectation. What's on the device stays put, the mismatch is listed
entry by entry, and a person decides what happens next — because sometimes the 3am fix was
right, and software that silently overwrites it is making the night
worse. If intent and reality are supposed to agree, you don't keep
writing when they don't.

The claim goes as far down as CONFIG_DB and no further. Below that,
SONiC's daemons turn database entries into kernel and ASIC state, and
they can fail with the database in perfect shape — a race between two
daemons, a fifteen-character kernel limit that quietly killed a
dataplane while every check said green. Both are in this document
because both happened. Below CONFIG_DB the system watches and tests;
it doesn't prove.

This document is in two parts. **Part 1 — The Architecture** presents
the principles that define the system: the Node thesis, the domain
model, the delivery contract, intent tracking, and shared object
lifecycles. These are the ideas that make software-driven networking
possible on SONiC. **Part 2 — The Discipline** presents the
implementation conventions that keep the architecture sound as the
system grows: code ownership, naming, API boundaries, and testing
practices.

Not all principles carry the same weight. Some are convictions — ways
of thinking about the Node, device reality, isolation, and platform
relationships that shape the architecture from the ground up. Others
are established engineering practices that the system subscribes to
and enforces rigorously. A few are style preferences where reasonable
alternatives exist. The summary table at the end marks which is which.

This document also has an applied twin. `DESIGN_PRINCIPLES_NEWTRON.md`
takes each concept here and applies it in newtron's terms — SONiC
mechanics, named types, code anchors. This document owns the concept
and its rationale, independent of any one implementation; the newtron
document owns the application, and deliberately does not restate this
one. The crosswalk lives in the newtron document's summary table
(**Universal §** column) and is enforced by a machine-checked conformance test: every
concept here must be claimed by at least one applied principle there.

One more thing. These principles were arrived at through years of
building, testing, failing, and rebuilding. Each one exists because a
previous approach failed in a way that demanded a better answer. They
are not theoretical — every conviction in this document was earned by
living with the consequences of getting it wrong first.

---

# Part 1 — The Architecture

---

# I. The Thesis

Three principles define what the system is and what it promises.
Everything else in this document follows from them.

## 1. The Node — Intent and Reality in One Object

Erosion begins wherever a tool keeps notes about a device — a stored
model, maintained by its own code path, that must stay synchronized
with the machine forever. The Node — a software object that
represents a device, not the device itself — is how this system keeps
no notes. It is the single representation of expected state, computed
fresh each time it is needed, by one code path that runs from either
end: from spec files for a device that does not exist yet, or from
the intent records a live device carries.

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
  the projection. Used to apply operations and deliver them. Its
  intents originate from specs and this session's operations; the
  device's own intent records are not read — reading them is what
  actuation means.

- **Actuated**: The Node is connected and actuated — intents loaded
  from the device's own intent records. The projection is
  rebuilt by replaying those intents via the same code path. The
  drift guard is active: it refuses writes when device CONFIG_DB
  diverges from the projection.

Same type, same methods, same preconditions. The topology provisioner
creates an offline Node and calls the same methods the automation CLI uses
against a connected Node:

```
n = NewNode(specs, name, profile, resolved)
n.RegisterPort("Ethernet0", {"admin_status": "up"})
n.SetupDevice(setupOpts)              // metadata + loopback + BGP + VTEP
iface = n.GetInterface("Ethernet0")
iface.ApplyService("transit", opts)   // VTEP precondition passes
entries = n.ExportEntries()            // projection IS the accumulated state
```

The projection is not a mock — it is what makes the code path
genuinely identical. Without it, preconditions would have nothing to
check in offline mode. Applying a service needs to verify the VTEP
exists. Binding an interface to a VRF needs to verify the VRF was
created. The options without a projection are to skip the checks —
breaking the one-code-path guarantee — or to maintain a separate
tracking mechanism, which creates the second representation this design
eliminates. The projection simulates the state transitions a real
device would undergo, so preconditions in offline mode are real
preconditions — not stubs.

After every operation, the projection is updated, making each
operation's output visible to subsequent preconditions:

- Create the VRF "CUSTOMER" — projection now has `VRF|CUSTOMER`
- Bind an interface to "CUSTOMER" — precondition `VRFExists` passes
- Configure the VXLAN tunnel endpoint — projection now has `VXLAN_TUNNEL`
- Apply a service on the interface — precondition `VTEPConfigured` passes

An offline Node with all intents actuated IS a connected Node's expected
state. An actuated Node's projection — rebuilt from the device's intent
records — IS what an offline Node would produce from the same specs and
profile. The three states are not analogous — they are literally the
same computation, differing only in where the intents come from and
where the projection goes.

This is the thesis. Delivery guarantees, offline provisioning, drift
detection, intent recording — all follow from a system where intent and
reality share a type, a code path, and a set of invariants.

### Provisioning vs operations

Three states of the same object yield two modes of use — not as
separate systems, but as different initializations of the same
computation.
Day-0 — deploying hardware, imaging the OS, wiring the topology — is
outside the system's scope (a separate lab or
infrastructure tool handles it). The system's world begins at Day-1.

**Provisioning** — Day-1, build provisioning — is the one operation
where intent replaces reality entirely. An offline Node builds the
complete desired state — every VLAN, every VRF,
every BGP session, every service binding — by running the same methods
in the same order that an operator would run interactively. The
projection is exported as CONFIG_DB entries and delivered by reconcile
— overwriting whatever the device had before. This is the
only path where the system asserts authority over device state.

**Operations** — Day-2 in industry parlance — are mutations against
the projection. Before every operation, the projection is re-derived
from the latest intents — ensuring each operation sees
fresh, authoritative state. Preconditions check the projection, not raw
device CONFIG_DB. In actuated mode, the drift guard also fires: if
device CONFIG_DB diverges from the projection, the operation is refused
until the operator reconciles. Drift detection (§21) answers the
divergence question when asked; reconcile delivers the projection
to fix it.

The same methods run in both cases. The same preconditions fire. The
same schema validation catches invalid entries. Only initialization and
output differ: offline Nodes start empty and build up the projection for
later export; actuated Nodes replay the device's intent records to rebuild
the projection and apply changes through it. This is not a convenience — it is the guarantee. A feature
added to one mode is immediately available in the other, because there
is no other. A bug fixed in one mode is fixed in both, because there
is only one code path to fix.

---

## 2. Three Properties of One Code Path

The one-code-path design produces three structural properties that
would otherwise need to be built and maintained as independent features
— with independent bugs, independent test suites, and independent
drift.

**1. Delivery guarantees.** Because preview and execution share the
same code path, the ChangeSet that previews an operation IS the
ChangeSet that executes it — same object, not a copy, not a
re-derivation. Preview and execution cannot diverge because there is
nothing to diverge. (See §11 for the ChangeSet mechanism.)

**2. Offline provisioning.** The offline Node computes without writing
to a device, so a complete device configuration can be built in memory
and delivered later in one transaction. This is not a second
system — it is the same system in offline mode. Adding a new feature
to the incremental path automatically makes it available in the
topology provisioner, because the provisioner calls the same methods
on an offline Node. A service type that works interactively works in
full-device provisioning on the same day, exercising the same code,
validated by the same preconditions. (See §12.)

**3. Drift detection.** Comparing what a device should look like against
what it does look like normally requires a separate "expected state"
representation — a desired-state store, a state file, a journal of
applied operations. With this architecture, the expected state IS an
offline Node initialized from the device's specs, profile, and intent
records. Rebuild the projection via intent replay, read the actual device
CONFIG_DB, compare the two, and the diff is the drift. No
journal, no state file, no reconciliation engine — the expected state
is computed from the same code path that would produce it on a real
device. If the code path is correct for deployment, it is correct for
drift detection, because it is the same code path. (See §21.)

These three properties reinforce each other. Delivery guarantees mean
that what was previewed is what was applied — so drift detection can
trust the expected state. Offline provisioning uses the same code path
as reconstruction — so drift detection is exactly as precise as
deployment. And drift detection closes the loop — the consequences of
any divergence between intent and reality are immediately visible,
whether that divergence came from a failed apply, an external edit, or
a daemon that rewrote a table.

A system that maintained these as independent features would need three
implementations kept in sync. A system where they are consequences of a
single design decision — one code path, three states — gets them for free
and cannot lose one without losing the architecture.

---

## 3. The Enforcement Contract

Every capability a system learns is new surface area for failure. A
tool that manages VLANs can break in one way. Add BGP, and it can break
in two. Add ACLs, EVPN, QoS, LAGs, VRFs, static routes — each
primitive multiplies the surface for partial applies, stale state, and
orphaned entries. Growth and reliability are naturally opposed.

Most systems accept this tradeoff implicitly. Each new feature gets its
own verification logic, its own cleanup path, its own error handling.
The first five features maintain discipline. By feature fifteen, the
verification for feature three has drifted from the rest. By feature
thirty, nobody remembers what feature eight's rollback was supposed to
do. Reliability erodes not because anyone chose to let it — but because
per-feature reliability doesn't scale.

The only way out is to make reliability a property of the *pipeline*,
not of each feature that passes through it. The Node's operation method
is where the pipeline lives — preconditions, schema validation,
ChangeSet production, projection update, intent recording. Every mutating
operation flows through this pipeline. The one-code-path design (§1) is
what makes this possible: because all three states share the same pipeline, a guarantee proven
in one state holds in all. The
pipeline is not an aspiration documented above the code — it is the
code.

Concretely, the pipeline enforces four guarantees — schema validation,
ordered application, post-write verification, and symmetric reversal —
for every mutating operation, regardless of which primitive produced
it. §10 explains why each guarantee matters. §11–§18 describe the
machinery that implements them. The point here is structural: every
guarantee is a property of the pipeline, not of any specific primitive.
When a new primitive is added, it inherits them automatically. When an
existing primitive changes, they remain. The primitives are the
variable; the delivery contract is the invariant.

The opinions (§9) define what each primitive looks like. The delivery
pipeline (§10) ensures each primitive arrives safely. Together they
form the enforcement contract — the reason the system can accumulate
capability without accumulating fragility.

The system is never done — it is always acquiring new primitives, not
converging on a final set. The enforcement contract is what keeps that
growth sound.

---

# II. The Domain Model

The Node mediates between intent and reality — but what does reality
look like, and where does intent come from? These five principles
establish the domain model: SONiC as a database, specs as intent,
CONFIG_DB as reality, the interface as the point of service, and the
scope boundaries that keep each component's failure domain contained.

## 4. SONiC Is a Database — Treat It as One

Every layer of indirection between a tool and the system it manages is
a layer where information is lost. Device CLI output is a rendered view — it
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

The system interacts with SONiC exclusively through Redis — because
Redis *is* the data, not a description of it. CONFIG_DB writes
go through a native Redis client over an SSH-tunneled connection —
not through SONiC's `config` CLI commands. Route verification reads
APP_DB directly. ASIC programming checks traverse ASIC_DB's SAI object
chain. Health checks read STATE_DB.

The alternative — SSHing in and parsing device CLI output — is fragile in ways
that compound silently. `show ip route` output varies between SONiC
releases; a tool that parses it must be patched for every release.
`config vlan add` returns exit code 0 even when it silently fails; a
tool that trusts the exit code believes the VLAN was created when it
wasn't. Text parsing adds a translation layer between what the device
knows and what the tool sees — and every translation layer is a place
where meaning can be lost, reformatted, or silently dropped. Redis
eliminates that layer: the data structures *are* the integration point. A hash
in CONFIG_DB is the configuration, not a description of it.

When Redis cannot express an operation (persisting config to disk,
restarting daemons, reading platform files), device shell commands are used as
documented exceptions — each tagged in source as a CLI workaround with
a note on what upstream change would eliminate it. The goal is to
reduce these over time, not normalize them. Every shell call in the
codebase is either an inherent exception (the operation requires the
filesystem) or a temporary workaround (Redis could provide this but
doesn't yet). There is no third category.

---

## 5. Specs Are Intent; The Intent DB Is Authority

Terraform owns its state file. Kubernetes owns its etcd. They can be
reconcilers because they are the sole writer — if state drifts, it
drifted from *their* truth, and they can push it back. The sanest
architecture for any system that writes device state is a single owner.

The system IS that owner. It writes intent records to CONFIG_DB
alongside the entries those intents describe. The intent DB is the
primary state — the projection (expected CONFIG_DB) is derived from it.
External CONFIG_DB edits are drift, detected by the drift guard and
refused until the operator reconciles. Detection is scoped to the
tables the system writes: it compares its projection against those,
does not police tables it never authors, and — because the field check
is a subset — does not today catch an unexpected extra field added to
one of its own rows, even though such a ghost field can mislead a daemon
(§11). That is a known limit of the subset check, not a claim that extra
fields are benign.
The system does not support brownfield — two opinionated architectures
cannot converge on the same device; the scoping is how it shares one
CONFIG_DB with the platform's boot-established tables, not licence to
co-manage the ones it owns.

The paired framing that follows from this governs every operation:

**Specs** define what services, policies, and overlays are available.
They are the vocabulary of the network — "a service called transit
has eBGP peering with an ingress filter" — describing *how* each
primitive should behave, not *where* it should be applied. Which
interface gets which service is the operator's decision, made at
apply time via the automation CLI or HTTP API. Specs can live in
version-controlled JSON files, or be pushed at runtime by
an external system (a CMDB, a provisioning portal) via the API.
The system does not mandate where specs come from — only that they are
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
is supplied by the operator at apply time (as a CLI argument, or from
a topology file during provisioning). A filter reference says
`"ingress_filter": "customer-in"` — the system expands this into
numbered ACL rules from the filter definition.

This separation enables two properties that matter:

1. **The same spec applied to different devices produces different
   config** — because the concrete values come from each device's
   context, not from the spec itself.

2. **The same spec applied twice to the same device produces identical
   config** — because the translation is deterministic. This is what
   makes reconciliation idempotent.

### After application, the intent DB is the authority

Once intents are written, the intent DB (intent records stored on the
device in CONFIG_DB) is the primary state. The projection — the expected CONFIG_DB
— is derived by replaying those intents. External CONFIG_DB edits are
drift from what the device's own intents declare, not a new "reality"
that the system accepts. The drift guard detects the divergence and
refuses writes until the operator reconciles.

There is no background reconciliation loop — but the system is not
passive either. Every operation begins by re-deriving expected state
from the latest intents. If the
projection and device CONFIG_DB disagree, the drift guard fires. The
operator must either reconcile (overwrite the device to match intent)
or clear intents and start fresh.

Different operation types interact with this model differently:

- **Provisioning** is the initial act of establishing device state from
  intent. An offline Node builds the complete projection, then
  reconcile delivers it to CONFIG_DB — removing stale keys while
  preserving factory defaults (MAC, platform metadata, port config).

- **Basic operations** (CreateVLAN, ConfigureBGP) read CONFIG_DB to check
  preconditions — "does this VLAN already exist?" — but generate entries
  from specs and profile, not from device state.

- **Service operations** trust the intent record as ground reality.
  `ApplyService` reads CONFIG_DB for idempotency filtering on shared
  infrastructure (does the VLAN or VRF already exist?). `RemoveService`
  reads the intent record — not other CONFIG_DB tables, not
  specs — to determine what to tear down.

### Intent records are ground reality for teardown

Intent records live on the device, not in spec files. When an operation is
applied to a resource, the system writes an intent record to CONFIG_DB
that captures exactly what was applied — which VLANs, VRFs, ACLs, and
VNIs were created for that operation.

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

### Why not a reconciler — and why the system is a superset of one

A reconciler runs a continuous loop: read desired state, read actual
state, compute delta, apply delta. Terraform's `plan` + `apply` is
the manual version of this loop. Kubernetes controllers are the
automated version. Both require a single canonical source of desired
state to diff the device against.

The system does not run a reconciliation loop — but it has every
capability a reconciler has. Reconstruction (§21) produces expected
state from specs and intent records. Drift detection (§2) diffs
expected against actual. Reconcile (§21) delivers the fix through
the same pipeline that created the state. This is Terraform's
`plan` + `apply` cycle, using the same code path that provisions
and operates the device.

What the system adds beyond a reconciler:

- **Incremental operations with domain-aware reversal.** Terraform
  diffs full state. This system also has operation-level primitives
  (`ApplyService` / `RemoveService`) with intent-tracked reversal —
  forward and reverse are symmetric domain operations (§15), not
  mechanical state diffs.

- **Crash recovery.** Terraform's state file can diverge from reality
  after a crash — `terraform import` and manual state surgery are the
  recovery paths. The system's intent records live on the device. The
  drift guard detects incomplete operations (projection ≠ device
  CONFIG_DB). Reconcile is the recovery path — no external state
  surgery needed.

- **On-device state.** Terraform stores state in a file or remote
  backend, separate from the target. Intent records live on
  the device. No external state to lose, corrupt, or diverge.

- **Same code path connected and offline.** Terraform's plan runs against
  provider APIs. The offline Node runs the same methods
  that run on connected Nodes — the projection IS the plan, generated by
  the same code that executes incremental operations.

For incremental operations, the desired state is the projection —
derived from intent replay and updated by each operation. The system
does not run a continuous reconciliation loop, but it has full
reconciliation capabilities. It uses them on demand (drift detection,
reconcile), not continuously.

Two opinionated architectures cannot converge on the same device.
Device-reality checks minimize harm — they don't accommodate
existing config from a different architectural model.

**The intent DB is the primary state; the projection is its CONFIG_DB
expression; the device is where the projection is delivered.
Reconciliation is available; continuous reconciliation is not the
operating mode.**

### Baseline prerequisites are non-negotiable

The system tolerates writers it cannot see — those touching tables it
doesn't own (§5 scoping) — but it requires a device baseline it will not
share. SONiC supports two modes for BGP configuration: unified mode,
where CONFIG_DB entries flow through SONiC daemons to FRR, and split
mode, where vtysh configures FRR directly. A Redis-first system (§4)
writes BGP configuration to CONFIG_DB and depends on daemons to relay
those entries. Split mode breaks this path — vtysh bypasses CONFIG_DB
entirely.

Unified mode is non-negotiable. This is the one place where coexistence
of two configuration approaches is refused. The initialization command
establishes the baseline: unified mode enabled, factory artifacts
cleaned, platform-specific patches applied. After initialization, a
writer touching tables the system doesn't own is outside the drift
guard's view — tolerated because invisible, not accommodated as a
feature (§5); an edit to an owned table is drift. It refuses a writer
that changes the baseline itself.

Other baseline requirements may emerge as new primitives require them.
The principle is the same: state the prerequisites, establish them once
at initialization, and leave untouched only what it does not own.

---

## 6. The Interface Is the Point of Service

Every service delivery system must choose what it binds to. The choice
is consequential: whatever entity you choose becomes your unit of
lifecycle, your unit of state, and your unit of failure. Bind services
to the device, and every service change is a device-wide operation —
you cannot apply a service to one port without reasoning about all
ports. Bind to the topology, and every change is network-wide — you
cannot reason about one device independently. Bind to the interface,
and each port is independently manageable: one service binding, one
lifecycle, one blast radius.

This is not a code-organization choice. It is the fundamental
abstraction of the domain. A network *is*, at its core, services
applied on interfaces. Routing policy attaches to an interface. VRF
binding, VLAN membership, ACL application, QoS scheduling, BGP
peering — all are per-interface. The interface is where abstract intent
meets physical infrastructure:

- **The point of service delivery** — where specs bind to physical ports
- **The unit of service lifecycle** — apply, remove, refresh happen
  per-interface
- **The unit of state** — each interface has exactly one service binding
  (or none)
- **The unit of isolation** — services on Ethernet0 and Ethernet4 are
  independent

Isolation has one boundary: the container. A component that joins a
container — an aggregate that presents to the rest of the system as one
entity, or a shared domain with a single owner — cedes the
container-scoped portion of its state to that owner. Two members of the
same container are not independent in what the container owns; they stay
independent in everything else. Isolation holds between peers, not
between a member and the whole it has joined. This is the same rule that
puts a method on the smallest object with the context to run it:
container-scoped state belongs to the container, not to each member that
happens to carry it.

Because the interface is the unit of service in the domain, it is the
unit of service in the code. `ApplyService` lives on Interface — not
on Node, not on Network — because the interface is the entity being
configured, the point where a service becomes real. Verification
lives on Node because the node holds the device connection.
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

**Forwarding mode is the interface's fundamental configuration.**
An interface participates in a forwarding domain — either a bridge
domain (VLAN, L2) or a routing domain (VRF, L3). Both are the same
conceptual operation: binding the interface to a forwarding domain.
Bridged and routed are symmetric — same operation, same intent
lifecycle, same reverse. An interface that joins a VLAN's bridge
table and an interface that joins a VRF's routing table are making
the same commitment: "I forward packets in this domain."

The interface configuration layers naturally:

- **Physical** — port properties (mtu, speed, admin_status). Set
  once, rarely changed. Baseline infrastructure (§15) — its reverse
  is reconcile, not individual undo.
- **Forwarding mode** — which domain the interface joins. Bridge
  domain or routing domain. One binding per interface.
- **Policy** — ACL filtering, QoS shaping. Independent lifecycle
  from forwarding mode — changing a QoS policy does not require
  re-specifying the forwarding domain.
- **Service** — composite that orchestrates the layers above. The
  operator's primary tool; the individual layers exist for granular
  control outside of services.

Each layer above physical passes the coherence test (§17) — it
produces independently useful state, has its own intent record, and
has a symmetric reverse (§15). Forwarding mode is prerequisite:
an interface must be in a forwarding domain before policy can be
applied. But the layers are not coupled — they change independently,
at different rates, for different reasons.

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

**Platforms are global-only.** Platform definitions describe hardware
capabilities — HWSKU, port count, NIC driver — not network intent.
They have no meaningful per-zone or per-node variation.

Resolution produces a view for each device. This cleanly separates two
concerns: **what specs exist** (the three-level hierarchy) and **what
specs does this device see** (the merged view). Device-level code does
not know about zones, networks, or override logic. It asks for a service
by name and gets the right definition — already resolved.

### The view is derived, never kept

Decoupling definition from execution raises a timing question: when is a
device's view resolved? Resolve it once and keep it, and every spec change
made afterwards has to find its way into views already handed out — and
most changes cannot. A lookup that misses a kept view can be sent on to the
network, which catches a newly *added* definition. Nothing catches a
*replaced* one. An updated service, a policy deleted and re-created under
the same name, an override authored at a zone or a node: each leaves the
old definition in the kept view under the same name, the lookup hits it,
and the network is never asked. The device goes on executing a definition
the network no longer holds. Every check reads clean — the device and the
view it was configured from agree — and the divergence surfaces only when
something resolves the view from scratch, typically a restart, long after
the change that caused it, with nothing connecting the two.

So the view is never kept. It is resolved from the three levels at the
start of every unit of work, and that unit of work uses it throughout:

- **Fresh between units of work.** Every spec change reaches the next
  unit of work — added, replaced, deleted, or overridden at any level —
  because nothing remembers the previous answer. There is no catching up
  to do and no case to handle separately.
- **Fixed within one.** A spec written while an operation runs does not
  reach that operation. This holds only if a resolved view points at
  definitions nothing will edit again, so a spec write builds the next
  version of what it changes and publishes it whole, once it is stored —
  never editing in place what readers already hold. A refused or failed
  write then also leaves the specs exactly as they were.

The device state follows the same rule (§34: fresh state per unit of
work). The view of the specs is the other input an operation reads, and it
is derived the same way, at the same moment.

### Authoring overrides: the base-layer invariant

Resolution above is the read side. When a system also lets you *author* an
override at a narrower layer, one invariant keeps the layering sound: **a
value may exist at a narrower layer only if it also exists at the broadest
layer.** An override refines an existing base; it never introduces a name
that lives only at a leaf.

This is what keeps resolution total. Every consumer's lookup chain bottoms
out at the base layer, so a reference can never resolve from some vantage
points and dangle from others — a failure mode that is both expensive to
check (it is per-consumer) and impossible to tell apart from a typo. With
the invariant, integrity stays simple: forward checks run at the base
layer unchanged; deleting an override is always safe (consumers fall back
to the base); deleting the base — or a container still holding overrides —
is refused while anything references or overrides it. The trade is a small
authoring discipline (define the base first) for resolution that is total
by construction.

**Define once at the broadest applicable scope; override only where
necessary; resolve at every unit of work, never keep the result. An
override always rests on a base-layer definition.**

---

## 8. Scope Boundaries — What the System Owns

A tool that deploys infrastructure *and* configures devices *and*
orchestrates multi-device workflows has three jobs — and a refactor to
any one of them can break the other two. The blast radius of a change
is the entire tool, because the abstraction levels are entangled inside
a single process. This is the default architecture of most automation
systems, and it is the reason most automation systems are fragile.

The system operates per-device — one scope, one failure domain. Each operation targets one device,
translating specs into CONFIG_DB entries through an SSH-tunneled Redis
connection. The system never talks to two devices at once. Multi-device
coordination is not its job.

The system is a client-server architecture. The server loads
specs, maintains device connections, and exposes all operations as an
HTTP API. The automation CLI is one thin client; orchestrators are another kind
of client. Multi-device coordination — deciding what to apply, where,
in what order — belongs to orchestrators that consume the same API.
An E2E test orchestrator is one such consumer: it provisions
devices through the system, then asserts correctness
across the fabric. Observation primitives — a route lookup, a health
check — return structured data, not judgments (§14), so any
orchestrator can make its own decisions.

Good automation development requires a virtual twin — the ability to
stand up a faithful replica of the target network running real SONiC
software and exercise every primitive against it. Without this, you
are testing against documentation, not behavior (§37). A separate lab
tool provides this: QEMU VMs wired into topologies that the
system configures. The virtual twin is separate
infrastructure — it validates the automation, it is not the automation.

### Integration through owned data, reached by API

The natural instinct when integrating tools is to wire them into each
other — shared libraries, service registries, one reaching into
another's files. The integration model avoids that. Each kind of data
has exactly one owning tool (§27): the spec directory — the JSON files
describing the network, its devices, and its services — belongs to one
tool; lab runtime state belongs to another. A tool that needs data it
does not own asks the owner through the owner's API. It does not open
the owner's files or spawn its binary.

- The spec directory is owned by the tool that authors it; other tools
  read specs through that tool's API, by name.
- A device's runtime SSH port — a lab allocation — is resolved from the
  owning tool at the moment of connection, not copied into spec files
  that would then drift. A management address for real hardware, by
  contrast, is the node spec's own field: owned data read directly, not
  a copy of another tool's.
- Orchestrators invoke the owning tool's API, passing spec references by
  name.

This means no shared libraries (a change to internal types does not
require rebuilding anything else), no coupling to another tool's on-disk
layout (only to its API), and one writer per kind of data (§27). Each
tool is a separate binary with a separate failure domain.

---

# III. The Opinions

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
look on the device. The system makes that decision once, for every
primitive, and gives the operator everything else back.

The opinions live at the smallest possible level — the individual
CONFIG_DB entry pattern — not at the network level. The system does not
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
  The system constrains the building blocks, not the building.

Consistent primitives compose into a coherent network. This is not a
hope — it is a structural consequence. When every VLAN follows the same
pattern, every BGP session the same model, every service binding the
same lifecycle, the pieces fit together because they were shaped by the
same hand. Coherence is not imposed from above; it emerges from below.

---

## 10. Delivery Over Generation

Because the Node unifies intent and reality in a single code path —
specs flow in through the spec source, device state flows in through
the config database, and every mutation flows out through a ChangeSet — the
delivery guarantees are not bolted on after the fact. They are
structural properties of the pipeline described in §3.

Without delivery guarantees, configuration degrades. Not immediately,
and not obviously, but inevitably:

- **Partial applies leave orphaned entries.** A multi-entry operation
  fails partway through. The entries that landed have no owner. Nothing
  knows how to find them, nothing knows how to clean them up. They
  accumulate in CONFIG_DB, silently corrupting device state.

- **Overlapping writes munge shared state.** Two operations write to the
  same CONFIG_DB table without coordination. Fields from one overwrite
  fields from the other. Neither operation's intent is fully realized on
  the device. The problem is invisible until a daemon crashes or traffic
  blackholes.

- **Blind teardown corrupts what it doesn't understand.** Removal
  inspects current device state to guess what to delete. But if other
  operations have added entries since the original apply, teardown cannot
  distinguish its entries from theirs. It either removes too much
  (breaking other services) or too little (leaving orphans).

These are not edge cases. They are the steady state of any system that
treats delivery as someone else's problem. The delivery pipeline
addresses each one directly:

1. **Validated against schema.** Every CONFIG_DB entry passes YANG-derived
   constraint checking before reaching the device. A typo in a field name
   is caught at the point of write, not when a daemon silently ignores
   the entry thirty seconds later.

2. **Applied as one ordered set.** Every mutating operation produces a
   ChangeSet — a complete, ordered description of what will change —
   computed fully before any Redis write occurs. Dry-run is the default;
   execution is opt-in. The intent record leads the set, so
   configuration never reaches the device without the receipt that
   explains it. A composite delivery commits the whole set in one Redis
   transaction; an incremental operation writes its entries in order and
   stops at the first failure. Either way the ChangeSet records exactly
   what landed — and a crash leaves the receipt to recover from — but
   neither promises the daemons consuming those entries acted on them.
   That is verification's job, not application's.

3. **Verified by re-reading.** After execution, the system re-reads every
   entry it wrote and diffs against the ChangeSet. If anything is missing
   or different, you know immediately — not when a health check fails an
   hour later.

4. **Reversible by construction.** Every forward operation records what
   it did — on the device, as an intent record. Teardown reconstructs
   from what was actually applied, not from current device state that may
   have changed since. No guessing, no scanning, no "does this entry
   belong to me?"

These four are the enforcement contract of §3 — properties of the
pipeline, not of any primitive. What follows from that is the point here:
the pipeline absorbs growth, so individual primitives never have to earn
their own reliability.

---

# IV. The Delivery Contract

Opinions and delivery guarantees are promises. Promises without
machinery are aspirations. These eight principles describe the concrete
mechanisms — the ChangeSet that makes every operation previewable,
executable, and verifiable; the validation that prevents bad writes
from reaching the device; the symmetric operations that ensure
nothing the system creates becomes permanent debris; the verb
vocabulary that encodes lifecycle contracts in names; the operation
granularity that bounds coherence; and the write ordering that
respects SONiC's invisible dependency graph.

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
3. **Verification contract** — the verification primitive re-reads CONFIG_DB and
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

A ChangeSet is the unit of a single invocation — computed whole before
any write, and the boundary at which reversal is defined. If an
orchestrator makes multiple invocations and the second fails, deciding
whether to roll back the first is the orchestrator's responsibility.
The system provides the mechanism (each ChangeSet can be reversed
through domain operations); the orchestrator decides the policy.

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
diff, never a `DEL`+`ADD` of the same key (§43).

---

## 12. Dry-Run as First-Class Mode

Every mutating operation supports dry-run as the **default behavior**.
An explicit execute flag is required. Without it, operations preview
what would change and return.

This is not just a safety feature — it is an architectural constraint
that shapes how every operation is written. An operation that can
preview its changes without executing them *must* separate computation
from execution. The ChangeSet must be fully resolved — every table,
every key, every field — before any Redis write occurs. You cannot
write an operation that "figures out what to do as it goes," because
dry-run mode would have nowhere to stop.

This forced separation produces a second structural consequence:
offline provisioning. Because the system can
compute a full device configuration without connecting to a device —
it's just spec translation — it can build a complete configuration in
memory and deliver it later in one transaction. Offline
provisioning is not a second code path bolted on later; it falls out
of the same constraint that makes dry-run work. The offline Node
(§1) exists because of this forced separation — computation that never
touches Redis can run against the projection just as well as a real
one. The constraint that makes preview possible is the same constraint
that makes offline mode possible.

**Preview first. Execute deliberately. The same code does both — and
the constraint that makes preview possible is what makes offline
provisioning possible.**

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
device at all. This is done at two distinct levels — one for
business logic, one for data format — and both must pass before a
single byte reaches Redis:

### Preconditions enforce business logic

Every mutating operation runs precondition validation before the
ChangeSet is even generated:

```
precondition("apply-service", ifName)
    .RequireInterfaceExists(ifName)
    .RequireInterfaceNotLAGMember(ifName)
    .RequireNoExistingService(ifName)
    .RequireVTEPExists()        // if EVPN service
    .Result()
```

Preconditions are built into the operation, not bolted on by the caller.
You cannot call `ApplyService` and skip the checks — they run as the
first step of the operation. This is application-level referential
integrity for a database that has none.

For removal operations, the system consults the intent records to
determine whether shared resources (VRFs, VLANs, ACLs) are still
referenced by other service bindings before deleting them. A VRF used by three interfaces
isn't removed until the last interface unbinds from it.

### Schema validation enforces data format

Every ChangeSet passes through validation before any Redis write.
The system maintains an internal schema derived from SONiC YANG models
that checks types, ranges, enums, and patterns for every table and
field:

```
function ChangeSet.Apply(node):
    // ... precondition checks (business logic) ...
    error = this.Validate()
    if error:
        return error  // schema violations → no writes at all
    // ... Redis writes ...
```

The schema is **fail-closed**. Unknown table → error. Unknown field →
error. Every table the system writes must have a schema entry. Adding a
write to a new CONFIG_DB table without declaring its schema produces a
validation failure — catching misspelled field names at the point of
write, not when a SONiC daemon silently ignores the entry thirty
seconds later.

**YANG is the authority** for value constraints. Ranges, enums, and
patterns in the system's schema must match the SONiC YANG model. When
they diverge, the deviation is documented with an explanation.

**Preconditions and schema validation together make the invalid states
unrepresentable at the API level.** The operator who passes a bad value
gets an immediate, specific error — not a daemon crash thirty seconds
later.

### Two kinds of refusal — and they are not the same

Pre-operation checks refuse work for two fundamentally different
reasons. The first: "the resource you're targeting doesn't exist." The
VLAN isn't in CONFIG_DB. The interface isn't on the device. The VRF was
never created. This is a precondition failure — the operation's subject
is absent.

The second: "the resource exists but can't be safely modified." The
VRF has interfaces still bound to it. The IP-VPN has service bindings
that reference it. The operation's subject is present, but acting on
it would damage other consumers. This is a conflict — its own error
kind, naming the consumers that still depend on the resource.

The two must return different error types because callers respond to
them differently. During normal interactive use, both are errors — the
operator sees a message and adjusts. But during automated recovery
(rolling back a crashed operation), "doesn't exist" means the forward
operation never created the resource — skip it, nothing to undo. "Has
active consumers" means something the recovery path didn't expect —
stop and let the operator investigate.

Every "resource not found" check — whether in the precondition checker,
a lookup method, or an inline existence check — must return the
precondition-failure kind, distinct from a conflict. This is not a style
choice. Any code path that needs to distinguish "missing" from
"conflicting" depends on the error type to make that distinction. A
lookup that returns a generic error "not found" is indistinguishable
from a lookup that returns "still in use" — and a recovery path that
cannot tell them apart must treat both as fatal, losing the ability to
gracefully skip missing resources.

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

The line is drawn at what the system can *know* versus what it can only
*see*.

**Assertions** check the system's own work. The one verification
primitive re-reads every CONFIG_DB entry just written and diffs against
the ChangeSet. If
anything is missing or different, it's a bug in the system or a device
anomaly. There is exactly one assertion primitive — because there is
exactly one write mechanism (the ChangeSet). This assertion is
absolute: the system knows what it wrote, so it can verify with
certainty.

**Observations** return device state as structured data: a route
lookup returns a route entry (or nil), a SAI-chain read returns the
resolved chain, a health check returns a health report. These don't
know what the "correct" answer is — they report what they see and let
the caller decide what it means.

The reason observations cannot be assertions: "Is this route correct?"
depends on what other devices are advertising, what the fabric topology
looks like, what filters are in play, whether another operator just
changed something. The system operates on a single device. It has no
visibility into the network-wide state that would make a route
"correct" or "incorrect." Only an orchestrator that sees multiple
devices can make that judgment.

There is a floor beneath even the assertion. Re-reading CONFIG_DB
proves the write reached the database; it cannot prove the daemons
below CONFIG_DB turned it into kernel and ASIC state. Usually they do.
When they don't, the database is a perfect record of a device that
isn't configured. A VRF name one character past the fifteen the Linux
kernel allows was accepted by CONFIG_DB, by the drift guard, and by the
intent snapshot — every assertion the system can make read green —
while the kernel `ip link add` failed silently and the dataplane was
dead (RCA-052). Below CONFIG_DB the system can only observe: a poll of
downstream state, a health read, a ping from a test. It asserts to the
database and observes past it, and does not mistake the observation for
a proof.

This creates a clean four-tier verification hierarchy:

| Tier | Question | Who Answers |
|------|----------|-------------|
| CONFIG_DB | "Did my writes land?" | The system (assertion) |
| APP_DB | "Did the route appear locally?" | The system (observation) |
| Operational | "Is the device healthy?" | The system (observation) |
| Cross-device | "Did the route reach the neighbor?" | Orchestrator |

Orchestrators compose the system's primitives across devices — they
never re-implement them. When an orchestrator needs to check CONFIG_DB,
it calls the same verification primitive. When it needs to read a
route, it uses the same observation.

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

Every mutating operation must have a corresponding reverse.
If the system can create a VRF, it must be able to delete that VRF. If
it can apply a service, it must be able to remove that service. If it
can bind an ACL to an interface, it must be able to unbind it. No
CONFIG_DB state created by the system should require a human with
`redis-cli` to clean up.

**Exception: baseline operations.** Device-lifetime initialization
(`setup-device`) writes loopback, BGP globals, VTEP, device metadata,
and optionally route-reflector configuration. These have no individual
reverse — you never tear down BGP from a fabric switch without
rebuilding the device. Their collective reverse is reconcile, which re-derives the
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
created."** The distinction sounds pedantic and is not. Nothing records
what was created — expected state is re-derived from current definitions,
so a value that moved since the apply reads as its new value everywhere a
teardown could look. A reverse built to remove a remembered extent is
therefore built on something that does not exist, and it under-deletes
the moment a definition shrinks.

What a reverse can know is which space belongs to it, and that follows
from ownership: single-owner tables (§27) plus one binding or none per
consumer means a resource's own rows are its alone to clear. Where the
space is enumerable from the resource's identity — a fixed set of address
families, an index range the schema validates every write against — the
reverse sweeps it, and deletes for members that were never populated are
no-ops. Where it is not enumerable, because the names are derived from
content and cannot be guessed, the forward records the names it generated
so that the space becomes enumerable (§25). Where each member is itself a
recorded decision, the dependency graph enumerates it and children are
cleared before parents.

Ownership is also the limit. A reverse clears its own space and refuses
when another owner still holds something inside it: deleting a routing
table refuses while interfaces are bound to it rather than unbinding them,
because those records belong to their interfaces.

Seen this way the baseline exception above is not a different mechanism.
`setup-*` has no individual reverse because the space it owns is the whole
device, and the operation that clears the whole device is reconcile.

The current operation pairs:

| Create | Remove |
|--------|--------|
| `CreateVLAN` | `DeleteVLAN` |
| `CreateVRF` | `DeleteVRF` |
| `ConfigureInterface` | `UnconfigureInterface` |
| `BindIPVPN` | `UnbindIPVPN` |
| `CreatePortChannel` | `DeletePortChannel` |
| `ApplyService` | `RemoveService` |
| `BindQoS` | `UnbindQoS` |
| `BindACL` | `UnbindACL` |
| `AddBGPPeer` | `RemoveBGPPeer` |
| `AddBGPEVPNPeer` | `RemoveBGPEVPNPeer` |
| `BindMACVPN` | `UnbindMACVPN` |
| `ConfigureIRB` | `UnconfigureIRB` |
| `CreateACL` | `DeleteACL` |
| `AddStaticRoute` | `RemoveStaticRoute` |
| `SetProperty` | `ClearProperty` |

Baseline operations (no individual reverse — remediation is reconcile):
`SetupDevice`. A `set-*` verb is not automatically reverseless:
`set-property` has a real `clear-property` reverse and belongs in the
table above; only the `setup-*` device baseline is replaced as a unit
rather than undone piecewise.

VLAN membership is not a standalone operation — it is a forwarding
mode decision (§6). Joining a VLAN bridge domain and joining a VRF
routing domain are the same operation on an interface; the pair
`ConfigureInterface`/`UnconfigureInterface` covers both.

PortChannel members and ACL rules remain standalone symmetric pairs
because they are container-subject operations (§30) — the operator
manages the container's children directly, not through an interface
forwarding-mode decision.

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
| `create*` | `delete*` / `destroy*` | `createVlanConfig` / `destroyVlanConfig` |
| `enable*` | `disable*` | `enableArpSuppression` / `disableArpSuppression` |
| `bind*` | `unbind*` | `bindIpvpn` / `unbindIpvpn` |
| `assign*` | `unassign*` | `assignIpAddress` / removal via key |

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
can be safely removed. Dependency checking scans the node's intent
collection (actuated intents) in addition to CONFIG_DB, ensuring that
shared resource removal accounts for all declared consumers — not just
what happens to be present in the database at scan time. Rollback is
therefore an orchestrator concern: if an orchestrator applies services to
three interfaces and the second fails, it calls `RemoveService` on the
first — not "reverse the first ChangeSet." The system provides
reference-aware building blocks; the orchestrator decides when to
invoke them.

**If the system creates it, the system must be able to remove it. No
orphans, no manual cleanup, no `redis-cli` required.**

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
There is one mechanism here, not two: the record leads the change set it
describes, so for a sequential delivery this is an ordering requirement —
the receipt is written before the writes it covers — and for an atomic one
it is already guaranteed, since the record commits with the entries or not
at all.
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
projection (from intent records on the device) diverges from actual
CONFIG_DB. Reconcile re-delivers the projection. No timer, no
threshold, no edge cases.

This pattern applies beyond intent records. Anywhere a heuristic
(timeout, polling interval, retry count) is used to detect a condition,
ask first: is there a structural fact that already proves it? A file
that exists proves it was written. A process that responds proves it's
alive. Structural proofs are binary — they are either true or false.
Heuristics have thresholds, and thresholds have edge cases. One timer
survives in this design, and it is named as what it is: a crashed
lock-holder can prove nothing, so the device lock carries an expiry as
its liveness backstop. The lock guards concurrency, nothing more —
detecting what a crash left behind is the projection comparison above,
which needs no clock.

### Symmetry is an axis, not a direction

Create-and-remove is the symmetry that bites first, because asymmetry there
accumulates state until the device is unknowable. But it is one axis of a
broader law: **a resource must be reachable the same way through every path
that touches it.** Two more axes follow from the same logic and rot in the same
way.

**Every write has a matching read.** When a write gains a dimension — a scope, a
tenant, a version — or a field, every parallel path that addresses the same
resource gains it too: the read, the list, the query. A field you can set but
not get is not a feature; it is a place data goes to hide. The loss is invisible
because the read cannot show it — the value was written, the read returns the
resource without it, and nothing looks wrong until the value is needed and isn't
there. A write you can aim at a variant no read can fetch is the same defect
turned sideways: you can change a thing you cannot inspect.

**Every load-time check is a write-time check.** If the loader rejects a state,
the writer must reject it too, from the same validator. The alternative is a
system that cheerfully persists what it cannot reload: the write succeeds,
returns success, lands on disk — and the next load fails on the very bytes the
write produced. Write-time validation must be a superset of load-time
validation, and the only guarantee of that is one validator both call. Two
validators for one invariant are two writers of one truth (§27): they drift, and
the write path becomes a way to manufacture corruption that reports success.

The test for every axis is a round trip. Forward and reverse: create it, reverse
it — is the device clean? Read and write: write it, read it back — is the field
there? Validation: write it, reload it — does the load succeed? A path that fails
its round trip is a one-way door, and one-way doors are where state goes to rot.

---

## 16. Verb Vocabulary — The Name Is the Lifecycle Contract

The leading verb of an operation name is not a style choice — it is a
contract about the operation's lifecycle behavior. An operator who knows
the verb knows whether a teardown command exists and what it's called.

| Verb | Lifecycle | Reverse |
|------|-----------|---------|
| `setup-*` | Device-lifetime. Done once at provisioning. | reconcile |
| `set-*` | Field assignment. Per-resource. | `clear-*` |
| `create-*` | Named resource with independent lifecycle. | `delete-*` |
| `add-*` | Instance in a collection. | `remove-*` |
| `bind-*` | Relationship between resources. | `unbind-*` |
| `apply-*` | Composite (service, policy). | `remove-*` |
| `configure-*` | Multi-field configuration of existing resource. | `unconfigure-*` |

QoS uses `bind-qos` / `unbind-qos` (not `apply-*`) because a QoS policy is a shared
device-wide object referenced by per-interface bindings — the same shared-object model
as ACLs and IP-VPNs (§24).

Two rules follow:
- `setup-*` = no individual reverse; its collective reverse is
  reconcile. (`set-*` is not in this class — `set-property` reverses
  with `clear-property`.)
- Every other verb has a specific reverse verb. A developer adding a
  `create-*` operation must also implement `delete-*` in the same
  commit (§15).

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
  globals but no loopback has an ASN that points nowhere. These
  fragments are not operations — they are implementation steps of one
  operation.
- Proliferates intent records. Five records for one conceptual activity
  means five crash recovery decisions and five places where partial
  completion leaves the device broken.
- Forces operators into multi-step sequences where failure mid-sequence
  leaves a non-functional device with no single "undo."

**Too large** — combining past the coherence boundary:

- Loses independent lifecycle management. Resources created inside a
  giant composite can't be added or removed later without redoing
  everything.
- Makes the reverse operation all-or-nothing.
- Prevents the incremental operations that operators use daily.

**The test**: if this operation completes but nothing else runs afterward,
is the device in a state that makes sense? A device after baseline setup
has a functioning foundation. A device after only "configure loopback"
has an IP address with no routing protocol to advertise it.

This principle connects to:
- §15: the operation boundary defines what has a symmetric reverse
- §19: one resource = one intent record
- §11: one operation = one ChangeSet

### Right-sizing intent records

The coherence test determines not only what constitutes an operation
but what constitutes an independent intent record. If a mutation
doesn't produce independently useful state, it doesn't get its own
record — it updates the intent of the resource it belongs to.

The resource is the unit of intent (§19). Operations create, evolve,
and delete a resource's intent record over its lifetime. The record
captures the resource's current state — not a log of operations that
acted on it.

Three categories:

- **Standalone resources** pass the coherence test and have
  independent lifecycles. VLANs, VRFs, ACLs, PortChannels,
  interfaces, overlays, static routes, the device baseline. Each
  gets one intent record.

  IRB is standalone but distinct from the forwarding mode pattern.
  An IRB creates a routed interface on a bridge domain — it
  requires both VLAN and VRF to exist, and spans both. It is not
  an interface choosing bridged or routed; it is the entity that
  bridges L2 and L3. This is why IRB has its own operation and
  intent, separate from the interface forwarding mode.

- **Structurally subordinate children** fail the coherence test —
  they are not independently useful without their container. An ACL
  rule without its ACL table is a fragment of nothing. A bonded port
  without its LAG has surrendered its independent forwarding role.
  These are tracked in the parent's intent, which evolves as
  children are added and removed.

- **Forwarding domain members** — interfaces that join a VLAN or
  VRF — pass the coherence test. An interface in a VLAN is
  independently useful; it forwards packets in that bridge domain.
  These get their own intent record. The container doesn't need to
  know its members because the members know which container they
  joined.

The distinction between the last two: is the relationship a
forwarding decision or a structural subordination? A forwarding
decision is an interface-level choice — the interface retains its
identity and chooses which domain to participate in. The interface
is the subject; the container is context. Structural subordination
is the opposite — the child surrenders its identity to become a
component of the parent. The container is the subject; the child
is the component.

---

## 18. Write Ordering and Daemon Settling

CONFIG_DB is a flat key-value store, but its consumers are not. The
daemons that react to CONFIG_DB changes — orchagent, vlanmgrd, vrfmgrd,
intfmgrd, bgpcfgd, frrcfgd — impose an invisible dependency graph on
entries that Redis itself knows nothing about. Write entries out of
order and Redis reports success. The daemon silently ignores the entry,
crashes, or enters an unrecoverable state. The database accepts it; the
system rejects it — and the rejection is silent.

This is not theoretical. During provisioning of a two-node topology, a
device received a VRF entry (`VRF|CUSTOMER`) and a VRF-bound interface
entry (`INTERFACE|Ethernet2` with `vrf_name=CUSTOMER`) in the same
atomic Redis pipeline. CONFIG_DB was perfect — every entry present,
every field correct. But Ethernet2 had no IP address and no VRF
binding in the kernel. Pings failed. Health checks failed. Nothing in
any log said why.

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
device. Note what this is and isn't. Ordering entries *within a single
delivery* does not help here — a composite commits them together and
the two daemons still race, which is exactly how this bug reproduces.
What separates them is time: the VRF settles before the interface is
written. Where that settling can't be arranged ahead — a cold provision
writes both at once — the binding is verified afterward and re-driven if
the kernel dropped it, because intfmgrd does not retry (RCA-037). So the
honest rule has two halves: order entries within a delivery so a daemon
consuming them in sequence sees parents first, and for a dependency that
crosses daemons into the kernel, gate on the downstream state settling.
That gate is a wait, and pretending it away is what this race punishes.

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
the slice returned by config functions — not by inserting sleeps
between writes:

- Config functions return entries in dependency order. Callers
  concatenate them in the correct sequence.
- Composite delivery sends entries to Redis as a single MULTI/EXEC
  transaction, preserving dependency order.
- Incremental operations write entries to Redis sequentially in
  dependency order.

There are no sleep calls in the write path. If a developer feels
the need to add a sleep between CONFIG_DB writes, it means the ordering
is wrong or the daemon has a bug — both of which deserve investigation,
not a timing band-aid. "No sleeps" is not "no waits": a sleep is a timer,
a guess at a duration, while the settling gate a cross-daemon kernel
dependency needs (the race above) polls for a structural fact — the
kernel device exists — and proceeds the instant it does. That is a wait
on a fact, not on a clock (§15).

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

1. **Post-provisioning convergence.** After reconcile delivers
   the full config, daemons need time to process everything. Test suites
   handle this with polling-based health checks (a settling poll with
   configurable timeout and interval), not hardcoded sleeps.

2. **Inter-daemon races.** When two daemons process related entries from
   the same atomic commit, one may finish before the other creates a
   prerequisite. These are documented as RCAs with root causes and
   workarounds.

**Within one delivery, write ordering is a compile-time property: config
functions encode it in the slice they return. Across daemons it is not
orderable at all — a dependency that crosses a daemon boundary needs a
runtime gate that polls for the fact it is waiting on. Either way the wait
is on a fact, never on a clock: no sleeps in the write path, and test
suites verify settling by polling.**

**When adding a new CONFIG_DB table:**

1. Identify its YANG dependencies — what must exist before it.
2. Place its entries after the dependency in the creation order.
3. Place its deletion before the dependency in the removal order.
4. If tests reveal a daemon race, document it as an RCA. Do not add
   sleeps to the write path.

---

# V. What the Node Records

Operations flow through the Node and produce CONFIG_DB entries. But
the Node must also remember what it has done — for crash recovery, for
drift detection, for teardown months later by someone who wasn't there
when the operation was applied. These five principles govern what the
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

The resource is the unit of intent. The intent key is the resource
— not the operation that created it. Multiple operations act on the
same resource over its lifetime: creation writes the intent, deletion
removes it, mutations in between evolve it. For containers with
structurally subordinate children (§17), child mutations update the
parent's intent — an ACL rule added to a table evolves the table's
record. Forwarding domain members (§6, §17) carry their own intent
on the interface — the container doesn't track them. The intent
record captures the resource's current state — what should exist
now — not a journal of operations. This keeps intent O(resources)
per device (§23), not O(operations over time).

There is no separate "declared but not yet applied" state: every
record the device carries is *actuated*, written in the same change set
as the configuration it describes and ahead of it. Writing the receipt
first means configuration never lands without a record that explains
it — the direction that matters for recovery. The reverse can happen: a
crash can leave a receipt whose entries were only partly written,
because the entries go in one at a time. That needs no special
detection — on the next connect the projection is replayed from
whatever records the device carries, the drift guard compares it
against actual CONFIG_DB, and whatever a crash left half-written
surfaces as ordinary divergence for reconcile to re-deliver. No zombie
detection, because the receipt is always there to replay from.

There is no type discriminator field that says "this is a service intent"
or "this is a VRF intent." The Operation field (e.g., `apply-service`,
`configure-bgp`, `setup-evpn`) identifies the composite that was applied,
and the code path for that operation knows what Params to expect. Adding a
new operation type requires no schema change to the intent record — only a
new Operation value and the corresponding forward/reverse implementations.

The Node intermediates all intent. On connect, the node loads existing
intent records from CONFIG_DB. Mutations (apply, remove, refresh) update
the node's intent collection as part of the operation. In offline mode, intent records accumulate alongside projection entries.
In actuated mode, the Node replays intents from the device's
intent records to reconstruct the projection. This makes the
Node the single point of intent truth for its device — whether offline,
connected, or actuated.

Rollback operates at the intent level, not the ChangeSet level. To roll
back an operation, the orchestrator calls the domain-level reverse for that
intent (RemoveService, UnbindQoS, etc.). Shared resources are handled by
the same dependency-aware logic described in §15: the reverse operation
scans actuated intents for remaining consumers before deleting shared
infrastructure. Mechanical ChangeSet reversal remains unsafe for the same
reason it has always been unsafe — it lacks the sharing context that only
domain operations possess.

The unified model recognizes that every managed resource deserves the same
treatment: a persistent record of what was applied, surviving crashes,
sufficient for both reversal and drift detection, bounded by
infrastructure rather than time.

---

## 20. On-Device Intent Is Sufficient for Reconstruction

The device carries enough intent to reconstruct its expected CONFIG_DB
state. The intent table records which operations are applied to which
resources, with all parameters needed for both teardown and
reconstruction. Combined with current specs, the intent record tells you
exactly what CONFIG_DB entries should exist. No external history, no
journal replay, no off-device state needed.

This closes the gap between provisioning (topology-defined baseline)
and the evolved device (post-provision operations). The topology
provisioner calls the same methods on an offline Node (`SetupDevice`,
`ApplyService`, etc.); exporting the projection yields the expected CONFIG_DB
after provisioning. The intent records give you everything that happened
since — each one carries enough information to replay the operation
through the replay path and produce the incremental CONFIG_DB entries. Together, they reconstruct the full expected state at any point
in the device's lifetime.

The existing principle "intent records must be self-sufficient for reverse
operations" (§15) extends here: **intent records must be self-sufficient for
reconstruction of expected state.** Teardown is one consumer; drift
detection is another. Same data, different purpose.

Self-sufficiency is a property of the recorded-intent **store**, not of each
record read in isolation. A record carries what its own reverse needs; where
that reverse depends on the current shape of a container the record belongs
to — which members remain, how many consumers a shared resource still has —
it reads that shape from sibling records in the same store. This stays
self-sufficient: the store is the system's own recorded intent, and reaching
sideways to a sibling record is not reaching outward to an external
definition. The rule "a reverse never re-resolves definitions" (§15) is
unchanged; what widens is *where in the store a reverse may read* — its own
record, and the sibling records that establish the container's current shape.

This makes a specific demand on intent record design: every field needed to
regenerate the expected CONFIG_DB entries must be stored in the intent record.
When adding a new forward operation, ask not only "can the reverse find
everything it needs in the intent record alone?" but also "can reconstruction
regenerate the expected entries from the intent record alone?" If a future
forward operation creates infrastructure that the intent record can't
reconstruct, drift detection breaks silently — and there is no test
that catches it until someone asks "why doesn't drift show this entry?"

**The device carries its own intent — not as history, but as living
records that evolve as operations are applied and removed.**

**Right-sizing intent for reconstruction.** An intent record must
contain everything needed to reproduce its resource's CONFIG_DB
entries. For simple resources, the creation parameters suffice. For
containers with structurally subordinate children (§17) — ACL rules,
PortChannel members — the intent must include the current membership
state. Without it, reconstruction produces an empty container and the
diff shows false drift on a correctly configured device.

Forwarding domain membership is the opposite case. VLAN members and
VRF interfaces carry their own intent (§6, §17), so the container's
intent stays simple — just the container's own properties. Members
are reconstructed from their own intents, not from the container's.

**Orphaned intents — when a referenced definition is gone.**
Reconstruction replays intent against *current* definitions, so an intent can
reference a definition (a spec / policy / template) that was removed or renamed
after it was applied — an orphaned intent. The tension between "the intent
record is authority" and "reconstruct from current definitions" resolves in
favor of the definitions: an orphaned intent is state with no backing
definition — reconcilable drift, not a fatal inconsistency. Two rules follow.
**Reconstruction tolerates it** — a replay step that fails *solely* because its
definition no longer resolves is skipped, not fatal, so the managed object
stays readable; one orphaned record must not break every read of it. The skip
covers two cases — an intent whose definition no longer resolves, and one whose
preconditions no longer hold on the current device (a policy recorded against a
resource that can no longer accept it) — both left in place to show as drift. Any
other replay error still aborts, so reconstruction never silently swallows a real
fault. **The orphan
surfaces as drift, and is deletable** — skipping leaves its state out of the
reconstructed expectation, so it shows as drift against actual state; removing
it needs no definition, because the reverse operation is self-sufficient from
the intent record (§15). A record actuated on the device but missing from the
definitions should be deletable: reconcile removes its state and the stale
record. Deleting an orphaned intent is the correct reconcile outcome, not a
refusal to read.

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
immediate to historical. The system can verify the cumulative effect of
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
outside reconcile is a second write path. It would construct CONFIG_DB
entries outside the Node's operation pipeline — without ChangeSet tracking,
without schema validation, without precondition checks, without intent
recording. It would bypass the one-code-path thesis to fix a problem that
the one-code-path thesis detected. The cure would undermine the diagnostic.

Drift remediation is reconcile: rebuild the projection from intent
replay (§1), deliver it (§10), verify it landed (§14). The same code path that detected the drift produces the fix. No
second system.

Reconcile supports two modes. Full mode overwrites the device's CONFIG_DB
from the projection wholesale (a config reload followed by a complete
rewrite); every subscribing daemon tears down and rebuilds internal state
for every entry it watches, whether drifted or not. Delta mode patches only
the entries drift detection flagged, without a config reload. Delta mode is
the surgical fix — targeted writes, but through the same operation, and the
entries it writes were already validated when originally rendered into the
projection. Both modes are one operation with a mode parameter, not two code
paths. The anti-pattern is a remediator that bypasses reconcile entirely —
not one that writes fewer entries.

---

## 22. Dual-Purpose Intent — User Params and Resolved Params

Each intent record stores two kinds of parameters:

- **User params**: what the operator requested. Service name, IP address,
  peer AS. These are the inputs to the operation.
- **Resolved params**: what was derived from specs and written to the
  config database. VNI values, VLAN IDs, policy names with content
  hashes. These are values the operator didn't specify but that the
  operation computed.

The record is the union. The two purposes read different fields:

**Snapshot** (§21) extracts user params only. Replay re-derives resolved
values from current specs. This is what §21 demands: derive expected
state from authoritative sources, not from a frozen copy.

**Teardown** (§20) reads resolved params rather than re-resolving specs.
The guarantee that buys is narrower than it appears, and the difference
matters: teardown needs no resolver, so it survives a definition being
**deleted**. It does not see what was applied. Reconstruction rewrites a
record's resolved params from the definitions as they read at that
moment, so a definition that **changed** is reflected in the record, and
the device's older state surfaces as drift for remediation rather than
being handled by teardown.

If you snapshot resolved params, you bake in stale values — §21 breaks.
If teardown re-resolves definitions, it fails outright the moment one is
gone, exactly when teardown is what the operator needs — §20 breaks. The
union satisfies both because the two consumers read orthogonal fields.

When adding a new operation, ask two questions:
1. "Which params does the operator specify?" → user params, Snapshot
   emits them.
2. "Which additional values does the operation compute?" → resolved
   params, teardown reads them.

**Container membership fields** — ACL rules, PortChannel members —
are user params. The operator chose them explicitly; they are not
derived from spec resolution. Snapshot emits them because there is
no spec to re-derive them from. Teardown reads them for
reconstruction but also scans the projection for actual members.

---

## 23. Bounded Device Footprint

Every system-owned record in CONFIG_DB must have a cost proportional
to the device's physical infrastructure (ports, interfaces, VLANs) or
bounded by a fixed constant — never proportional to the number of
operations performed over time.

CONFIG_DB is operational infrastructure: `config save` serializes it,
`config reload` deserializes it, daemons scan it at startup. Unbounded
growth degrades device operations for data that no SONiC daemon will
ever consume.

The intent record is O(resources) per device — one per managed resource
(interface, VRF, overlay), and it captures current state, not a journal:
re-applying a resource updates its one record in place rather than
appending, so the footprint tracks the infrastructure, never the
operation count. A bounded rollback history would follow the same rule —
a fixed cap, not a number that climbs with operations — but is not
written today; a reserved, drift-excluded table awaits it.

This principle killed the append-only journal design: after seven years
of operations, CONFIG_DB would be dominated by thousands of history
entries that no SONiC daemon reads, slowing every `config save`,
`config reload`, and `KEYS *` scan. The fix was not to add compaction
or archival — it was to recognize that history does not belong in the
configuration database at all. Audit history belongs in structured
logging or an external store. CONFIG_DB is for intent.

When adding a new system-owned CONFIG_DB table, ask: **"does the entry
count grow with time or with infrastructure?"** If the answer is time,
either cap it with a fixed bound (rolling history) or move it out of
CONFIG_DB entirely.

---

# VI. Shared Objects and Policy

Parts I–V treat each operation as self-contained: one ChangeSet, one
interface, one service. But CONFIG_DB resources are not always
self-contained. ACLs, route maps, prefix sets, and peer groups are
shared — created by one operation, consumed by many, and dangerous to
delete before the last consumer is gone. These three principles govern
how shared objects coexist with independent lifecycles.

## 24. Policy vs Infrastructure — Shared Objects Have Independent Lifecycles

Some CONFIG_DB entries exist for a single interface and die with it.
Others are shared across the network and must outlive any individual
consumer. These are fundamentally different objects with fundamentally
different lifecycles, and conflating them — as most config automation
systems do — forces a choice between two failure modes: premature
deletion (removing an ACL that another interface still needs) or
permanent leakage (never removing anything for fear of breaking a
consumer).

**Infrastructure** is how traffic is carried: a routing table, the
protocol configuration inside it, an interface's address, a neighbour of
its own. **Policy** is a rule about traffic: which packets are
permitted, which routes are accepted, how a packet is queued. That
distinction is what an operator already thinks in, and it holds
regardless of how any individual object is stored.

Apply a transit service to Ethernet0 and two different things come into
being. The routing table, the ACL and the QoS policy are created because
the network needs them, and they will outlive Ethernet0. What belongs to
Ethernet0 is smaller: an address, a binding to that routing table, a
place in the ACL's port list, a queue map on the port, a neighbour of its
own. Apply the same service to nine more ports and the first set is not
created again — only the second. Remove Ethernet0 and only the second
goes. That last part is not an optimisation: an ACL protecting four
interfaces must survive the removal of three.

Now change one of those shared objects. There are two ways to do it, and
they differ in what anyone watching the network can observe while it
happens. Build the complete new version and switch members over, and the
only behaviours that ever exist are the old one and the intended one.
Change the object where it stands, and every partial state along the way
is live traffic's problem too.

| | Build the new version, switch members to it | Change it where it stands |
|---|---|---|
| **Policy** | an ACL, a route map, a prefix set | a QoS policy |
| **Infrastructure** | — none today | the routing table, its BGP peer group |

Which way to go depends on what those partial states cost. A filter's
terms are evaluated as a set, so a partial set is a rule nobody wrote:
traffic admitted that should be blocked, or blocked that should pass.
That is expensive enough that filters are always built and switched —
which needs a name that tells one version from the next, so the name is
derived from the content. A QoS policy is made of parts too, but its
partial states misqueue rather than misadmit; nothing is permitted or
denied that shouldn't be, so it changes where it stands under a stable
name. Infrastructure's parts stand alone — a second neighbour does not
invalidate the first — and moving an interface into a freshly built
routing table would rebuild every adjacency it had, which costs more
than the edit avoids. §25 weighs this.

**Membership is derived, not stored twice.** Which interfaces reference a
shared object is computed from the intent records; CONFIG_DB is where
that answer is delivered, not where it is looked up. It lands in one of
two shapes — the object lists its members (an ACL's `ports` field), or
each member names the object (`vrf_name` on an interface,
`peer_group_name` on a neighbour). Both deliver the same derived fact;
neither is a third kind of entry.

None of this is taxonomy for its own sake. It drives the implementation
of every create and every delete.

---

## 25. Content-Hashed Naming — Version Shared Objects by What They Write

A filter with forty terms is protecting a customer edge. Someone widens
one prefix in the spec. Rewriting that filter in place is not one act:
each term removed and re-added is a change the dataplane picks up on its
own, and in between, the rule in force is neither the old one nor the
new one. Remove a permit before its replacement lands and legitimate
traffic is dropped. Remove a deny and unwanted traffic is admitted. The
more terms, the longer that window stays open — and nobody wrote the
rule that is enforced while it is.

So a change of content produces a new object rather than an edit to the
one in use: the complete replacement is built, members move to it, and
the original is removed. What the naming makes possible is a transition
in which no half-written rule is ever in force. Whether a given delivery
path takes that option is a separate matter — one that removes the
superseded object before installing its replacement reopens the window
this exists to close, which is the argument §48 makes for a single row,
at the scale of a rule.

Two versions cannot share a name, so the name carries a hash of the
content it was built from:

```
ACL_TABLE|PROTECT_RE_IN_1ED5F2C7
ROUTE_MAP|ALLOW_CUST_IMPORT_A1B2C3D4|10
PREFIX_SET|RFC1918_5F2A8B3E|10
```

The hash is computed from the **generated CONFIG_DB fields** — the
key-value pairs that would be written to Redis — not from the spec
definition: sorted keys, sorted entries, SHA256, first four bytes as
uppercase hex. A future version that adds a field produces a different
hash, which is correct, because new fields are new content. There is no
canonical form to maintain alongside the spec and no version number to
forget to bump. The hash answers one question: what would this object
write?

Three things follow. A change of content surfaces as a change of name,
visible at the key rather than buried in a field. The forward path that
creates an object and the reverse path that removes it agree on which
object they mean without ever coordinating. And the hash is
deterministic, so an unchanged spec yields an unchanged name — a refresh
is a no-op for that object — while restoring a spec restores its name, so
a revert costs nothing and needs no record of what was there before.

When these objects reference each other the hashes cascade bottom-up. A
prefix set is hashed first; a route map that references it incorporates
the hashed name, so changing one prefix propagates a new hash up the
chain. The cascade stops where a shared object is named for what it is
rather than what it contains: at the peer group it becomes a field
update, not a new name.

Where the hash sits inside the name is a readability choice, not a
correctness one. Removal never searches for these objects: the forward
path hands back each name it generated, the operation's intent record
keeps them, and teardown deletes exactly those names. Any layout works —
pick the one that sorts usefully for whoever has to read the store.

The superseded object goes with the change that replaced it. Leaving it
would make footprint grow with the number of edits rather than with the
network (§23), and a content-derived name is what makes it unambiguously
the one to remove.

Refreshing a service after a spec edit leaves the old-hash objects
behind — nothing points at them, but nothing has deleted them either. The
refresh compares two lists: the names the service recorded before the
change, and the names it records after. The difference is what to delete.
No search is needed, because the record of what was created is the record
of what to remove.

This applies only where the name is ours to choose. A row the platform
keys for us — device metadata, a global setting, a per-interface instance
keyed by its interface — has no second version to build, so a change to
it is always a change in place.

The same split decides removal. Where the system chose the name, nothing
can guess it back, so the forward records what it generated and teardown
deletes exactly those names; where the platform keys the row, the name is
derivable and teardown enumerates the space instead of remembering it.
§15 states the rule that follows.

---

## 26. BGP Peer Groups — The Protocol's Native Sharing Mechanism

When ten interfaces use the same transit service with BGP routing and
the route map changes, the naive approach writes ten `BGP_NEIGHBOR_AF`
updates — ten Redis writes, ten keyspace notifications, ten frrcfgd
processing events. At a hundred interfaces, it's a hundred. The update
count scales linearly with the number of consumers, and each update is
a window where some neighbors have the old policy and others have the
new one.

BGP already solved this problem. Peer groups are the protocol's native
template inheritance mechanism. The system creates a `BGP_PEER_GROUP`
named after the service; neighbors reference it; shared attributes
(route maps, admin status) live on `BGP_PEER_GROUP_AF`:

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

# Part 2 — The Discipline

---

# VII. Code Architecture

The architecture in Part 1 is only as durable as the code that
implements it. These eight principles encode the guarantees into code
structure — file boundaries, method placement, type hierarchies — so
that the architecture is a property of the code, not an intention
documented above it.

## 27. Single Owner Per Data Object

The ChangeSet (§11) is the single representation of what an operation
does. That guarantee breaks if two files construct entries for the same
table with different field sets — the ChangeSet faithfully records
whichever construction site ran, and the inconsistency surfaces as a
daemon failure on a different platform, hours later.

A CONFIG_DB table is one kind of data object — a structured chunk of
state with an implicit schema and dependent consumers. The same failure
mode applies to every kind: a configuration file, a runtime allocation,
a counter in shared memory, an in-memory map. Two writers operating
against an implicit shared schema diverge silently the moment either
evolves; the inconsistency surfaces later, somewhere unrelated, as a
stale field, a missed event, a configuration that worked yesterday.

Every data object that admits no multi-writer story has exactly one
owner — a single module, file, or program responsible for its
construction, writes, and deletion. Consumers call the owner's
interface. The interface changes with scope; the rule does not:

| Scope                       | Owner's interface                                          |
|-----------------------------|------------------------------------------------------------|
| File within a module        | direct function call into the owning file                  |
| Module within a program     | direct function call into the owning module                |
| Program within a system     | the program's HTTP API                                     |
| Daemon within a platform    | the daemon's own protocols (Redis pub/sub, file watches)   |

The granularity of enforcement is chosen by the cost asymmetry of the
data object. Where a mis-write surfaces late and unpredictably and
where one-owner-per-table is cheap to maintain, ownership tightens to
the file level — finer than most software systems use. Where the data
object spans process boundaries, ownership coarsens to the engine
level, enforced by HTTP APIs. The principle is the same; the mechanism
scales to fit.

The CONFIG_DB application is the most mechanically visible: each table
has exactly one owning file — file-level enforcement justified by the
cost asymmetry above (wrong field set → daemon failure on a different
platform, hours later). Composites call the owning primitives and
merge their ChangeSets. The project-specific ownership map lives in
DESIGN_PRINCIPLES_NEWTRON.md §27.

Locality does not grant ownership. A file any program can open and a
Redis any client can connect to are no more co-owned than a Go struct
any package could import. Ownership is designated, not earned.

**One owner per data object; everyone else calls the owner.** When the
object's shape changes, the change propagates through callers, not
beside them.

---

## 28. File-Level Feature Cohesion

§27 names the owner of a data object. This principle widens the rule to
the feature surrounding it — reads, helpers, types, existence checks.
All code for a feature belongs in one module. `GetVLAN` and `VLANInfo`
belong with the VLAN owner just as much as `CreateVLAN` does.

Four module roles enforce the boundary:

- **Delivery module** = delivery mechanics only (§10). No CONFIG_DB
  table or key format knowledge.
- **Provisioning module** = provisioning orchestration (§1). Calls
  config functions but never constructs CONFIG_DB keys inline.
- **Each table-owner module** = sole owner of its feature.
- **Service translation module** = service-to-entries translation.
  Calls config functions from the table owners and merges their output.

**If you want to understand a feature, read one module. If you want to
change a table format, change one module.**

---

## 29. Pure Config Functions — Separate Generation from Orchestration

The offline Node (§1) works because entry construction has no side
effects. If a config function opened connections or checked
preconditions, it couldn't run offline — and the one-code-path thesis
would break. Purity is not a style preference; it is what makes
offline mode possible.

Config functions take identity parameters and CONFIG_DB state, return
a list of entries, and do nothing else. Three forms:

- **Package-level functions** for stateless construction:
  `createVlanConfig(vlanID, ...)`, `createVrfConfig(vrfName)`.
- **Node methods** for config-scanning teardown that must read the
  correct device's state (§31): `n.destroyVlanConfig(vlanID)`,
  `n.unbindIpvpnConfig(vrfName)`.
- **Interface methods** for tables where the interface is the subject
  (§30): `i.bindVrf(vrfName)`, `i.assignIpAddress(ipAddr)`.

Operations call these functions and wrap the result:

```
function Node.CreateVLAN(vlanID, ...):
    return this.op("create-vlan", vlanName, ChangeAdd,
        preconditions: { Check(vlanID in 1..4094, "valid VLAN ID") },
        generator:     { return createVlanConfig(vlanID, opts) },
    )
```

The same config function is called by connected operations, the offline
topology provisioner, and delete operations. Change the table
format once; all paths update — because there is only one path.

**Generate entries in pure functions; orchestrate them in operations.**

---

## 30. Respect Abstraction Boundaries

§6 says the Interface is the point of service. This principle says
callers must use it. A caller that bypasses Interface to pass an
interface name as a string to a free function has two paths to the
same outcome — the path through the abstraction, which carries its
guarantees, and the path around it, which carries none. The second
path works until the edge case the abstraction was designed to prevent.

**Rule 1: If an operation is scoped to an interface, it is a method on
Interface.** `i.bindVrf(vrfName)` not `interfaceVRFConfig(intfName,
vrfName)`. Exception: container membership (PortChannel members, ACL
rules) where the container is the subject. VLAN membership is handled
by `configure-interface` — the interface is the subject (§6).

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

```
iface1 = node1.GetInterface("Ethernet0")  // switch1's Ethernet0
iface2 = node2.GetInterface("Ethernet0")  // switch2's Ethernet0

cs1 = iface1.ApplyService("transit", opts)  // scans switch1's configDB
cs2 = iface2.ApplyService("transit", opts)  // scans switch2's configDB
```

No shared mutable state crosses the Node boundary. A multi-device
orchestrator is purely an iteration concern — loop over Nodes, call
self-contained methods on each.

**Every device-scoped operation is a Node method. Cross-device
coordination belongs in the orchestrator, not in the Node.**

### The device is its own lock coordinator

The lock lives on the device's own Redis — STATE_DB, the
ephemeral state database that clears on reboot. The lock and the data
it protects share the same Redis instance: reachable together or
unreachable together. No external lock service, no split-brain between
lock manager and target device.

STATE_DB is the right home — locks are operational state, not
configuration. A rebooted device has no active sessions; its locks
should not survive the reboot. CONFIG_DB persists across reboots;
STATE_DB does not.

This follows directly from single-device scope (§8). Each device is
its own coordination domain. Two instances targeting different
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

**Not every verb has a paired reverse — a class of them guarantees a state rather
than creating a thing.** `setup` is already in this class (its
remediation is reconcile, §16); `ensure` is another member of it, naming an
idempotent guarantee of a mode or state that is not a discrete created record — its
reverse, if any, is reconcile or another state-`ensure`, never a `de-ensure`. The two
classes give a diagnostic to apply *at naming time*: **if the thing you are naming
creates a resource or a record, you can name its reverse (`delete`/`destroy`) — so it
is `create`, not a state verb.** Reaching for a reverseless verb on something that
creates a record hides a real create/destroy pair and the symmetry (§15) with it. The
inability to name a clean reverse marks a state verb; the ability to name one marks a
create.

**Exceptions.** Three categories of identifier may stay noun-form
without a verb prefix:

1. **Types and constructors.** Type names are the substantive content;
   constructors take the form `NewT` per Go's idiom (`NewServer`,
   `NewReader`). The type name carries the meaning; the `New` prefix
   is the verb-prefix slot.
2. **Predicates returning bool.** Idiomatically named with `is` / `has`
   / `can` prefix per Go convention: `os.IsNotExist`, `bytes.Equal`,
   `errors.Is`. The standard library follows this rule; project code
   should match it for predicates of its own.
3. **No-arg accessor methods (getters).** Methods that return a field
   or computed property with no side effects keep the property name
   without a `Get` prefix per Go convention: `(*os.File).Name()`,
   `(*time.Time).Year()`. Adding `Get` prefixes to fit the verb-first
   rule would fight idiomatic style throughout the codebase.

Action functions — anything that mutates state, performs I/O, or
makes a decision — get verbs always, no exceptions.

**Names describe domain intent.** `i.bindVrf(vrfName)` — a network
engineer understands it without knowing CONFIG_DB table names.
`interfaceBaseConfig(intfName, map{"vrf_name": vrfName})`
describes what it does to the database, not what it means.

---

## 33. Public API Boundary — Types Express Intent, Not Implementation

The public API package is the boundary. The node package, network
package, and device layer are internal. All external consumers — the automation CLI,
orchestrators, the HTTP server — import only the public API.

This boundary exists because the ChangeSet (§11), the Node (§1), and
the device layer (§4) must be free to evolve without breaking
consumers. When an orchestrator imported internal packages directly,
every internal refactor — a field rename, a method signature change,
a type reorder — broke the orchestrator. The internal and external code
were coupled through types that exposed implementation, not intent.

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

## 34. Structural Guardrails

Five rules that each prevent a specific class of silent bug.

**Transparent transport.** The HTTP layer between Node and caller is
mechanical: decode → send to per-device actor → encode. No business
logic, no typed message structs. The server serializes per-device
access via channels (§31). SSH connections are reused; CONFIG_DB is
refreshed every request. Every layer with logic can drift; the
transport has none.

**Import direction — dependencies flow one way.** The network package
imports the node package, never the reverse. The spec-source seam (§7) breaks
what would otherwise be a circular dependency. Change a Node method →
blast radius is the node package plus callers. Change a Network method →
Node code is provably untouched.

**On-demand Interface state.** The Interface (§6) has exactly two
fields: parent pointer and name. All accessors read on demand from the
Node's ConfigDB snapshot. A previous design cached 15 fields — fifteen
opportunities per operation for stale state.

**Projection rebuild — fresh state per unit of work.** Before every
operation, the projection is re-derived from the latest intents. This ensures each operation sees fresh, authoritative
state — not stale cache from a prior operation. The device's view of the
specs is resolved again at the same point (§7). In actuated mode, the
drift guard also fires at this point, comparing the projection against
actual device CONFIG_DB.

**One mechanism per capability.** Within and across programs, every
mechanism — the connection layer, the verification representation,
the schema-validation table — is implemented once and consumed
wherever it's needed. A mechanism reimplemented in two places
diverges; tests pass against a different implementation than
production runs. Data ownership across programs is §27; mechanism
deduplication is the same instinct applied to *how* rather than
*what*.

---

# VIII. Working Conventions

The working conventions that prevent the slow erosion of Parts I–VII.

## 35. Normalize at the Boundary

Content-hashed naming (§25) requires that two code paths computing the
same hash from the same spec get identical results. If one path sees
`"protect-re"` and another sees `"PROTECT_RE"`, the hashes diverge and the
same content yields two different names: the forward path creates one
object while the reverse path looks for another, so nothing is ever
cleaned up. Boundary normalization is the precondition.

Names are normalized once, at spec load time: ALL UPPERCASE,
hyphens → underscores, `[A-Z0-9_]` only. After loading, every map key
(`Services["TRANSIT"]`), every cross-reference
(`ServiceSpec.IngressFilter = "PROTECT_RE"`), and every name that flows
into CONFIG_DB key construction is already canonical. Operations code
never re-normalizes names.

---

## 36. Platform Patching — Fix Bugs, Don't Reinvent Features

A Redis-first system (§4) must resist workarounds that invent custom
CONFIG_DB tables or parallel code paths to replace the community-intended
mechanism. Such workarounds create tables that community daemons can't
see, that break across SONiC upgrades, and that outlive the bug by years.

The test: **does the fix use the same CONFIG_DB signals and perform the
same intended actions?** If yes, it's a valid bug fix. If it introduces
a new table or replaces the community mechanism, it's reinvention.

Valid: a VNI polling daemon reads the standard `VRF` table and performs
`vtysh vrf X; vni N`. Same signal, same action, polling instead of
pub/sub.

Invalid: a custom `TOOL_VNI` table. Callers write to a non-standard
table. Community daemons never see it. When SONiC fixes the bug, the
custom table remains as permanent debt.

**Patch what's broken; don't build parallel infrastructure around it.**

---

## 37. Observe Behavior, Don't Trust Schemas

Write ordering (§18) exists because SONiC daemons have implicit
dependencies that no schema documents. orchagent silently ignores a
VLAN entry missing `admin_status`. vrfmgrd crashes if VRF arrives
before its VLAN interface. frrcfgd processes BGP entries only at
startup, not runtime. The gap between what the schema permits and what
the system does is where the hardest bugs live.

Before implementing a SONiC feature:

1. **Find the SONiC CLI path.** Read SONiC CLI source for tables, fields, order.
2. **Run it on a real device.** Configure via the SONiC CLI. Capture CONFIG_DB.
3. **Read the daemon source.** Understand processing order and APP_DB output.
4. **Implement.** Same entries, same order.
5. **Test in isolation.** Focused suite before composite integration.

**Schema tells you what's valid. Behavior tells you what works.**

---

## 38. Greenfield — Backwards Compatibility Is a Non-Goal

A greenfield system has no installed base. When a format or API changes,
change it everywhere in one commit. No compatibility shims, no
deprecated aliases, no dual-format detection. The initialization command
scrubs factory state once; after that, no operation checks for legacy
formats.

**Write code for the system as it is today, not as it was yesterday.**

Two exceptions, narrowly scoped:

1. **External platform releases.** Underlying platforms (kernels,
   distributions, hardware) change schemas and daemon behavior between
   releases. A greenfield project still has to ride those changes —
   this is multi-platform support (§39), not backwards compatibility.

2. **External HTTP API contracts.** When the project's HTTP API has
   external consumers (a browser frontend, operator scripts, third-
   party tools) whose release cadence is independent of the server's,
   routes carry a `/<service>/v<n>/` version segment. The version is
   *the* breaking-change escape hatch: when the wire shape changes
   incompatibly, `/<service>/v(n+1)/` ships alongside `/<service>/v<n>/`
   so consumers do not break in lockstep with a server upgrade. Each
   service is at its own independent version.

   Inside the binary, this is still greenfield: one current version,
   no compatibility shims, no aliases. The version segment is the
   *only* concession. Internal callers update in the same commit as
   the server. Internal RPC between binaries that ship as a
   coordinated set does not need the segment — the "change it
   everywhere" rule applies.

## 39. Multi-Version Readiness — Version Differences as Data, Not Code

Version differences should be **data** — schema deltas, capability
tables, field mappings — consumed by the same code path. Pure config
functions (§29) that take a version-keyed schema table produce
version-correct entries without branching.

Three boundaries make this possible: all Redis through the device layer
(§4), all operations through Node (§31), all entry construction in pure
functions (§29). These boundaries exist for other good reasons. This
principle says: **do not erode them.** The seams that make
multi-version possible are the same seams that make the architecture
clean.

---

## 40. Testing Discipline

Drift detection (§2) and verification (§14) depend on observing
device state after daemons have processed CONFIG_DB entries. SONiC's
asynchronous daemons make this observation unreliable without
discipline.

### Verification must not pass vacuously

A check that finds zero items must **fail**, not pass. Zero results
means the daemon hasn't processed entries yet — not that all checks
passed.

```
// WRONG — passes when results is empty
for each hc in results:
    if hc.Status != "pass": return false
return true

// CORRECT
if len(results) == 0: return false
for each hc in results:
    if hc.Status != "pass": return false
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

---

## 41. HTTP API Boundary — Wire Shape Mirrors Canonical Types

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

A system that maintains canonical typed substrate internally
serializes those types directly to the wire. Derived or summary
forms — free-text previews, counts, opaque handles, name-to-count
maps — exist as additions alongside the canonical form, never as
the sole representation.

This principle is the HTTP-layer extension of §11 ("The ChangeSet
Is the Universal Contract"). §11 binds the implementation to one
substrate representation; this principle binds the wire to expose
that same representation. It is the API-boundary extension of §33
("Public API Boundary — Types Express Intent, Not Implementation").
§33 ensures public types speak domain vocabulary; this principle
ensures the wire faithfully serializes the substrate those public
types govern. There is no tension: §33 governs type *identity*
(internal vs public); this principle governs wire *shape*
(canonical vs summary). The public type and the wire form are the
same JSON; the boundary at §33 maps internal field names to public
field names, and this principle forbids transforming that shape
into a summary or handle.

Four rules:

1. **Canonical first, summary second.** If a typed primitive exists
   internally, the HTTP response exposes it directly. Any summary
   (free-text rendering, a count, a name-to-count map) is provided
   *alongside*, not *instead of*, the canonical form.

2. **No opaque handles.** A handle to internal state is paired with
   a `GET` endpoint that returns the handle's typed contents. A
   handle whose typed contents cannot be read is a black box at the
   wire — exactly what §11 and §1 reject internally.

3. **One typed diff vocabulary.** When multiple endpoints expose
   entry-level deltas (drift, preview, before-vs-after), they return
   the same diff type. §11's single-representation rule applies to
   wire as well as memory.

4. **Wire shape mirrors in-memory shape.** The JSON tags on the
   public types and the JSON output of HTTP responses are the same.
   Consumers reason about the substrate the system itself reasons
   about — no parsing strings, no stitching across endpoints to
   reconstruct what is one internal object, no opaque handles.

**The litmus test for any HTTP response:** "Could a consumer
reconstruct this from a typed primitive the system has internally?"
If yes, the endpoint exposes the typed primitive directly. If
consumers must parse strings, stitch across endpoints, or work with
opaque handles, the principle is violated and the response shape
changes.

Summary forms remain available for CLI rendering and low-bandwidth
consumers. The principle is satisfied when canonical types are
exposed alongside summaries, not when summaries are removed. Where
endpoints currently surface only a summary without the canonical
form alongside, the principle is violated; the violation closes by
adding the canonical type, not by removing the summary.

---

## 42. CONFIG_DB Composite Key Is the Identity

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
   key (§43). Key components are immutable through `update-X`.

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

The schema is the contract: it declares a key pattern for every
table, and that pattern is the identity model. New verbs read it before claiming what's mutable.

**The CONFIG_DB key is the identity. An update verb that changes it
isn't updating — it's deleting one row and creating another.**

---

## 43. In-Place Update Is Delivered In Place

When a consumer reacts to every state transition — not only to the final
state — an operation is defined by the states it makes observable, not just
where it lands. Two operations that reach the same final state through
different intermediate states are different operations. An **in-place edit**
keeps the object present and changes some of its fields. A **remove-then-add**
takes the object away, then brings it back. Their final states are identical;
to a consumer that tears down on "gone" and rebuilds on "present," their
behavior is opposite — one is hitless, the other a teardown cycle.

§42 makes the API honest about identity: `update-X` preserves the composite
key. But preserving the key in the *request* is not enough — the *delivery*
must preserve the object's **presence**. A consumer that re-reads the object
on every change notification, and tears down derived state when the object is
missing, turns a brief delete window into an outage — a session reset, a
forwarding gap, a filter that stops filtering — though only a field changed
and the identity never moved. The final state is correct; the consumer took
the intermediate state seriously.

Observable teardown is the opposite, and legitimate, intent. A replacement
that removes then re-adds does so *so that* the consumer sees the removal and
drops the state it derived from the old object (§11); stripping that removal
strands the derived state. Same final object, opposite required sequence — so
the two intents cannot share one delivery, and no delivery-layer heuristic can
collapse them: making every remove+add atomic silently converts teardown into
an edit and strands consumer state; keeping every remove+add observable
converts every edit into an outage. The state delta is identical for both;
the delta does not carry the intent.

The principle is small. Three rules:

1. **An update is delivered in place.** A field-level difference against the
   current object — write the changed fields, remove the dropped ones. The
   object is never absent. The consumer observes an edit, not a departure.

2. **A replacement is delivered observably.** The removal is the message —
   it is how the consumer knows to drop derived state before the rebuild.

3. **The caller declares the intent; the delivery layer never infers it.**
   Edit and replacement are distinct primitives the caller chooses between.
   No global rule can recover an intent the caller never expressed.

**The same final state can be reached by an edit or by a teardown. To a
consumer that reacts to each transition they are different operations — and
the caller, not the delivery mechanism, must say which.**

---

## 44. An Invariant Declares Its Enforcement

A rule is only as strong as whatever enforces it. Systems accumulate
invariants faster than they accumulate enforcement, and the gap between the
two is where conformant-looking code rots: the rule is written down, agreed
to, followed for a while — and then violated by a change that looked
reasonable, in a file nobody re-read, composed from parts that were each
individually correct.

Enforcement comes in three classes, and they fail differently:

- **By construction** — the violation is inexpressible. Once names are
  normalized at the boundary, downstream code cannot mis-normalize; once
  ordering is structural, there is no sleep to forget (the one wait that
  remains, across a daemon boundary, polls a fact rather than a clock —
  §18). This class cannot rot.
- **By machine** — a gate rejects the violation: a schema that fails closed,
  a completeness test that walks a registry. This class fails loudly, at the
  gate, on the change that introduced the violation.
- **By prose** — a document instructs a future reader. This class fails
  silently, later, somewhere else: review is diff-scoped, and a violation
  composed from individually-conformant changes appears in no diff at all.
  Dormant code drifts from the rules exactly the way an unmonitored device
  drifts from intent — and for the same reason: write-time discipline with
  no read path.

The principle is small. Three rules:

1. **Every invariant names its enforcement class.** An invariant that cannot
   say what enforces it is enforced by hope.

2. **Prose enforcement is debt.** Acceptable when incurred knowingly, tracked
   visibly, and repaid when the invariant matters — never the resting state
   for a rule whose violation is expensive.

3. **A checklist appearing twice is a registry not yet built.** When two
   rules instruct readers to keep N places in sync, the N places are one
   table that hasn't been written down as data. Build the table; walk it
   with a test; delete the checklists.

**The statement of a rule and the enforcement of a rule are different
artifacts. A system that tracks only the first will comply with its
principles at exactly the rate that its contributors re-read them.**

---

# Tensions and Resolutions

A coherent system of principles is not a system without tensions.
Several principles pull in different directions. None are contradictions
— but a reader who encounters one principle without understanding its
boundary with another will misapply it. These tensions are worth naming.

### Intent vs reality and provisioning

§5 establishes that the intent DB is the authority after application.
Reconcile is the operation where the full projection replaces device
CONFIG_DB wholesale. The resolution: reconcile is first-class — not an
exception, but the system's native recovery mechanism. Provisioning is
the initial reconcile. Post-provision reconcile fixes drift. Both use
the same code path: rebuild projection from intents, deliver, verify.

### Fail-closed schema and extensibility

§13's fail-closed schema means unknown tables and fields are errors.
This creates friction when adding new CONFIG_DB tables — the developer
must update the schema before any write works. The friction is
intentional. Adding a CONFIG_DB table is a significant act — it changes
what the system writes to devices — and should require the developer to
also declare the constraints. The cost is a few minutes per table; the
benefit is catching field-name typos at write time instead of
investigating daemon logs at 2 AM.

### Single owner and composite operations

§27 says one module owns each table. But composite operations like
`ApplyService` touch a dozen tables. Composites don't own tables — they
*call* the owning functions and merge the results. The service
translation module calls `createVlanConfig()`, `createVrfConfig()`,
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

§5 says the system owns the device's CONFIG_DB. It also says baseline
prerequisites are non-negotiable. The resolution: the baseline is a
precondition, not an ongoing constraint. The initialization command
establishes it once. After that, the drift guard watches only the
tables the system owns (§5), so a co-resident writer touching tables it
never authors is outside the guard's view — tolerated because it is
invisible, not accommodated as a feature. A writer that edits an owned
table is drift and blocks the next write; one that disables unified
mode or changes the baseline itself breaks the precondition the system
requires.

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
evolved. Separating the two causes needs three states, and only two of
them exist. Current specs give what *would* be applied now; the device
gives what is actually there. What *was* applied is not recorded —
reconstruction rewrites every spec-derived value in a record from the
specs as they read at that moment, so the record tracks the specs, not
the device. The missing piece is data, not a comparison: a diff written
against today's records reports whichever derived values happen to be
recomputed, which is a proxy for the quantity rather than the quantity.
So drift is reported without separating its two causes, and a spec edit
is treated exactly like a device edit — writes freeze, rather than the
spec change being carried as a refresh the device is simply behind on.

### Bounded footprint and rollback history

§23 says CONFIG_DB cost must not grow with time. The intent DB honors
this directly: one record per resource, updated in place, so a device
that has run 50,000 operations carries the same footprint as one that
has run 11. A rollback history would have to honor the same rule — a
fixed cap on entries, not a count that climbs with operations — which is
why that history has a reserved, drift-excluded table rather than an
open-ended log. That history is not written today; the
bound is a constraint on the design, not yet an enforced mechanism.

### Greenfield and multi-version

§38 says no backwards compatibility. §39 says support multiple SONiC
releases. §38 applies to the system's own code (types, APIs, key
schemas). §39 applies to the SONiC platform underneath. Supporting
202411 and 202505 is multi-platform support, like a compiler targeting
multiple architectures. There is no "old format" to maintain — only
multiple current SONiC schemas to produce.

### Thesis vs delivery framing

§1 makes the Node — one memoryless representation of expected state —
the central concept. §10 says delivery is what the system treats as
"the problem." And a reader can fairly ask why, if intent and the
device are meant to agree, so much of this document is machinery for
their disagreement — guards, reconciliation, settling checks. The
resolution: delivery is the *externally visible* promise; the Node is
the *architectural mechanism* that keeps it; and the disagreement
machinery is what keeping it costs on hardware and software that
never promised to cooperate. A system that stated the agreement and
shipped no guard would be synchronizing by hope. One code path makes
delivery guarantees structural rather than aspirational; the guard
makes the agreement honest rather than assumed.

---

# Summary

Legend, with the test each label has to pass: **C** = conviction — a choice specific to
this architecture that a competent engineer could reasonably make differently · **P** =
established practice — if the pattern has a name outside this system, it is P, however
specific its application here · **S** = style preference — could go the other way with no
functional consequence. A label is a claim, not a compliment; the P entries are not lesser
principles, they are the ones whose justification is already settled elsewhere.

| # | Principle | One-Line Rule | |
|---|-----------|---------------|-|
| 1 | The Node — intent and reality in one object | Expected state has one representation and one code path, recomputed fresh from specs or from the device's own records; the Node is that type | C |
| 2 | Three properties of one code path | Delivery, offline provisioning, and drift detection are structural consequences, not independent features | C |
| 3 | The enforcement contract | Per-feature reliability doesn't scale; make reliability a property of the pipeline | P |
| 4 | SONiC is a database | Every layer of indirection between tool and system is a layer where information is lost | C |
| 5 | Specs are intent; intent DB is authority | The intent DB is the primary state after application; the projection (from intent replay) is the expected CONFIG_DB; the system requires its baseline | C |
| 6 | Interface is the point of service | What you bind services to becomes your unit of lifecycle, state, and failure | C |
| 7 | Network-scoped definition, device-scoped execution | Define once at the broadest scope; the two lifecycles must not be coupled | C |
| 8 | Scope boundaries | The system operates per-device; mixing abstraction levels entangles failure domains | C |
| 9 | The opinion is in the pattern | Constrain the building blocks, not the building | C |
| 10 | Delivery over generation | Generation is solved; delivery — validate, apply in order, verify, reverse — is not | C |
| 11 | The ChangeSet is universal | Three representations of "what this operation does" will diverge; one representation cannot | C |
| 12 | Dry-run as first-class | The constraint that makes preview safe is the same one that makes offline provisioning possible | P |
| 13 | Prevent bad writes | A bad write that lands is already damage; prevent it before it reaches the device | P |
| 14 | Verify writes, observe the rest | Assert what you know (your own writes); observe what you don't (the network); return data, not judgments | C |
| 15 | Symmetric operations | A config database without reverse operations only accumulates; never enter a state you can't recover from; use structural proof (the projection either matches the device or it doesn't) over heuristic detection (staleness timers) | P |
| 16 | Verb vocabulary | The leading verb is a lifecycle contract: `setup-*` = no reverse, `create-*` = `delete-*`, `bind-*` = `unbind-*` | S |
| 17 | Operation granularity | An operation is the smallest unit that leaves the device in a consistent, independently useful state | C |
| 18 | Write ordering and daemon settling | The database is flat but its consumers are not; config functions encode dependency order in the slice | P |
| 19 | Unified intent model | One record per managed resource — keyed by resource, evolved by operations, carrying params for teardown and reconstruction; the Node intermediates all intent | C |
| 20 | On-device intent sufficiency | The device carries enough intent (intent records) to reconstruct expected state; intent record design must serve both teardown and reconstruction | C |
| 21 | Reconstruct, don't record | Derive expected state from authoritative sources (specs + intent records); CONFIG_DB is for intent, not history | C |
| 22 | Dual-purpose intent | User params for reconstruction (re-derive from current specs); resolved params for teardown (self-sufficient, spec-independent) | C |
| 23 | Bounded device footprint | CONFIG_DB cost must be proportional to infrastructure or bounded by a constant, never proportional to operations over time | P |
| 24 | Policy vs infrastructure | Shared objects outlive their members; whether a change builds a new version or edits one in place is a separate judgement, not a property of the category | P |
| 25 | Content-hashed naming | Rewriting a composed rule in place enforces rules nobody wrote; build the replacement and switch members to it, which needs a name derived from content | P |
| 26 | BGP peer groups | N individual updates scale linearly; BGP's native template mechanism makes it O(1) | P |
| 27 | Single-owner tables | If one file owns a table, inconsistency is structurally impossible | P |
| 28 | File-level cohesion | Organize by feature, not by layer — a feature scattered across files is a reconstruction, not a location | S |
| 29 | Pure config functions | Generate entries in pure functions; orchestrate them in operations | P |
| 30 | Respect abstraction boundaries | An abstraction that exists but is not used is worse than no abstraction at all | P |
| 31 | Node as isolation boundary | The most dangerous multi-device bugs are operations that silently target the wrong device | P |
| 32 | Verb-first, domain-intent naming | Systems absorb infrastructure vocabulary; name things after the domain, not the database | S |
| 33 | Public API boundary | Every internal refactor broke the orchestrator — until the type boundary separated intent from implementation; a boundary justified by one type applies uniformly to all | P |
| 34 | Structural guardrails | Five rules — transparent transport, import direction, on-demand state, projection rebuild, cross-program DRY — each preventing a class of silent bug | P |
| 35 | Normalize at the boundary | Normalize once at system boundaries; trust canonical form inside | P |
| 36 | Platform patching | Patch what's broken using the same signals and actions; don't build parallel infrastructure | C |
| 37 | Observe behavior, don't trust schemas | Schema tells you what's valid; behavior tells you what works; only observation reveals both | P |
| 38 | Greenfield | Write code for the system as it is today, not as it was yesterday | C |
| 39 | Multi-version readiness | Version differences should be data, not code; preserve the seams that make this possible | C |
| 40 | Testing discipline | Verification must not pass vacuously; convergence budget scales with entry count | P |
| 41 | HTTP API boundary — wire shape mirrors canonical types | Serialize the canonical type, not a summary; the public type and the wire form are the same JSON | C |
| 42 | CONFIG_DB composite key is the identity | Whatever makes the row's Redis key distinguishable is identity; `update-X` preserves it, key changes are remove + add | P |
| 43 | In-place update is delivered in place | To a consumer that re-reads on each notification, an edit and a remove+add differ; updates are field diffs that never remove the object, teardown stays observable; the caller declares which | P |
| 44 | An invariant declares its enforcement | Enforcement is by construction, machine, or prose; prose is debt, and a checklist appearing twice is a registry not yet built | C |
