# Unified Pipeline Architecture

How data flows through newtron. Every operation — topology provisioning,
interactive CLI command, drift detection, reconciliation — follows the
single pipeline described here.

```
                                  ┌───────────────────────────┐
                                  │                           │
                                  │     Abstract Topology     │
                                  │      (topology.json)      │
                                  │                           │   ◀┐
                                  └───────────────────────────┘    │
                                    │                              │
                                    │ ReplayStep                   │
                                    │ TOPOLOGY MODE                │ Save
                                    │ (topology authoritative)     │
                                    ▼                              │
                                ┌−−−−−−−−−−−−−−−−−−−−−−−−−−−−−−−−−−−−−−−−−−−−−−−−−−−−−−−−−−−−−−−−−−−−−−┐
                                ╎                                   Abstract Node                      ╎
                                ╎                                                                      ╎
                                ╎ ┌──────────────────────────────────────────────────────┐             ╎             ┌───────────┐
                                ╎ │                                                      │             ╎             │           │
                                ╎ │                      Intent DB                       │             ╎             │ API / CLI │
                                ╎ │                   (NEWTRON_INTENT)                   │             ╎  Tree       │           │
  ┌───────────────────────────▶ ╎ │                                                      │             ╎ ──────────▶ │           │
  │                             ╎ └──────────────────────────────────────────────────────┘             ╎             └───────────┘
  │                             ╎   │                                                                  ╎
  │                             ╎   │                            −−−−−−−−−−−−−−−−−−−−−−−−−−−−−−−−−−−−−−┘
  │                             ╎   │                           ╎                      ▲   config method               │
  │                             ╎   │                           ╎                      │   (mutation, both modes)      │
  │                             ╎   │ render                    ╎                      └───────────────────────────────┘
  │                             ╎   ▼                           ╎
  │                             ╎ ┌───────────────────────────┐ ╎
  │                             ╎ │                           │ ╎
  │                             ╎ │        Projection         │ ╎
  │ IntentsToSteps + ReplayStep ╎ │     (typed CONFIG_DB)     │ ╎
  │ ACTUATED MODE               ╎ │                           │ ╎ ─┐
  │ (device authoritative)      ╎ └───────────────────────────┘ ╎  │
  │                             ╎                               ╎  │
  │                             └−−−−−−−−−−−−−−−−−−−−−−−−−−−−−−−┘  │
  │                                 │                              │
  │                                 │ Reconcile (full/delta)       │
  │                                 │ Apply (incremental)          │ Drift (compare)
  │                                 ▼                              │
  │                             ┌−−−−−−−−−−−−−−−−−−−−−−−−−−−−−−−┐  │
  │                             ╎        Physical Device        ╎  │
  │                             ╎                               ╎  │
  │                             ╎ ┌───────────────────────────┐ ╎  │
  │                             ╎ │                           │ ╎  │
  │                             ╎ │     Actual CONFIG_DB      │ ╎  │
  │                             ╎ │       (Redis DB 4)        │ ╎  │
  └──────────────────────────── ╎ │                           │ ╎ ◀┘
                                ╎ └───────────────────────────┘ ╎
                                ╎                               ╎
                                └−−−−−−−−−−−−−−−−−−−−−−−−−−−−−−−┘
```

Three data stores, one pipeline, two authority modes (a third request
mode, loopback, is topology mode without a device, §3). The Abstract Node
holds **intent** (what should be configured) and **projection** (the
CONFIG_DB that the intents, with the node's current specs, produce). The
Physical Device holds **actual** (what exists in Redis). All paths flow through the Abstract Node — there
is no direct path between the Abstract Topology and the Physical Device.

**Two authority modes (same pipeline, different intent source):**
- **Topology mode** (top-down) — topology.json is authoritative. Intents flow down via ReplayStep. Reconcile pushes the projection to the device. Save, when a caller asks for it, writes the node's intents to topology.json.
- **Actuated mode** (bottom-up) — device intents are authoritative. Intents flow up via IntentsToSteps + ReplayStep. Mutations are applied incrementally. Save, when a caller asks for it, writes the device's intents to topology.json. Drift guard refuses writes if projection ≠ device.

**The unified pipeline (inside the Abstract Node):**
- **render** — every intent change produces entries that update the projection. One mechanism, both modes, all paths.

**Write paths into the Abstract Node (intent sources):**
- **ReplayStep** — replay topology.json steps into the intent DB (topology mode)
- **IntentsToSteps + ReplayStep** — read device NEWTRON_INTENT, replay into the intent DB (actuated mode)
- **config method** — API/CLI creates new intents interactively (both modes)

**Write paths out of the Abstract Node (delivery):**
- **Reconcile** (full) — config reload, then export the entire projection and ReplaceAll to device
- **Reconcile** (delta) — compute drift via DiffConfigDB, apply only drifted entries via ApplyDrift
- **Apply** (incremental) — write a single ChangeSet to Redis

**Read paths:**
- **Tree** — read the intent DB, return the intent DAG
- **Drift** — compare projection against actual CONFIG_DB, return differences
- **Save** — read the intent DB, write it to topology.json; runs only when a caller asks

**Reset paths (topology mode only):**
- **Reload** — discard unsaved changes, rebuild from topology.json
- **Clear** — discard all intents, empty node (ports only)

---

## 1. The Core Abstraction: Intent DB

The Node's primary state is its **intent collection** — the set of
NEWTRON_INTENT records in `configDB.NewtronIntent`. These intents declare
what should be configured on the device: which VLANs, VRFs, BGP peers,
services, ACLs, and so on.

The typed CONFIG_DB tables (`configDB.VLAN`, `configDB.VRF`,
`configDB.BGPGlobals`, etc.) are a **rendered projection** — derived
by replaying intents through config functions. They are not a "shadow" of
the device, not a cache of Redis, not a copy of anything. They are the
consequence of what the intents declare.

Replay reads two inputs: the intent records and the node's current specs.
A record holds the values that are unique to it and refers upward for the
rest — a definition, the node, the network (`DESIGN_PRINCIPLES.md` §22).
Each replayed operation looks those values up again in the specs the node
resolves at the start of the operation (§8, "RebuildProjection").

```
Intent DB (NEWTRON_INTENT records)  +  the node's current specs
    │
    │  replay each intent through its config function
    ▼
Projection (typed CONFIG_DB tables)
    │
    │  ExportRaw() / ExportEntries()
    ▼
Wire format ([]Entry / RawConfigDB)
    │
    │  PipelineSet / ReplaceAll
    ▼
Device (Redis CONFIG_DB)
```

**The device should match the projection. Drift is when it doesn't.**

The three data stores:
- Intent DB = what should exist (primary)
- Projection = what the intents, with the current specs, produce (derived)
- Device = what actually exists (observed)
- Drift = projection ≠ device (§8 says what this one comparison does not
  tell apart)

### What operational logic reads

Operational logic reads the Node's own state — its intent records and its
projection — and never the device's CONFIG_DB (`DESIGN_PRINCIPLES.md` §1,
"Provisioning vs operations"). Device initialization, which runs before
any record exists, is the one exception (§7). The device is read for the drift
comparison, for verifying a write, and for observing operational state
(§7); none of those reads decides whether an operation may proceed, other
than the drift guard's refusal.

The intent records are read for what a record states:

- **Idempotency** — each config method checks `GetIntent(resource)` at the
  top.
- **Existence of something an operation made** — `RequireVLANExists`,
  `RequireVRFExists`, `RequirePortChannelExists` and
  `RequireACLTableExists` check `GetIntent(resource)`, not `configDB.VLAN`.
- **Who still uses a shared object** (SAG_GLOBAL, QoS policies, route maps,
  a VLAN, a VRF) — the reverse operations scan the records for remaining
  users, not the projection's tables.
- **Membership queries** (PortChannel members, VRF interfaces) read intent
  params, not `configDB.PortChannelMember` or `configDB.Interface`.
- **Query and display methods** (`GetVLAN`, `GetVRF`, `ListVLANs`) build
  responses from intent records and params.

The projection is read for what no record states, because it is worked out
at replay or belongs to the platform:

- **Whether a VTEP is configured** — `RequireVTEPConfigured` and
  `ApplyService` call `configDB.HasVTEP()`. The VTEP's source address is
  derived from the node's loopback at replay and is in no record.
- **Ports** — a port's properties and the list of ports come from the
  projection's `PORT` rows. The rows are registered when the node is built;
  no intent creates one. The list of port channels is read from the
  projection too.
- **BGP peers that come from the node's own definition** —
  `BGPNeighborExists` checks the records first, then the projected
  `BGP_NEIGHBOR` rows, because those peers are written by the device
  baseline and have no record of their own.
- **The rules of a service's filter at removal** — `RemoveService` takes the
  rules to delete from the projected `ACL_RULE` rows of that ACL; the rules
  have no records of their own.
- **The port list of a service's ACL** — compared with the list worked out
  from the records, and corrected when the two differ.

The projection has two further uses:

1. **Device delivery** — `ExportEntries()` / `ExportRaw()` for
   Reconcile and Apply
2. **Drift detection** — comparing expected CONFIG_DB against actual

The intent record is the domain-level description. The projection is
its SONiC-specific rendering.

### Abstract Topology — Abstract Nodes

The Abstract Topology (`topology.json`) is to the real deployed network
as the Abstract Node is to the real device. It declares what the network
*should* look like — which devices exist, what ports they have, and what
intents (steps) each device should have. It is network-level intent.

`topology.json` is the file form of the Abstract Topology. It is a t0
mechanism: "it is only for bringing a switch to its intended, fully
recomputed state, in a build or a rebuild" (`docs/newtron-foundation-patterns.md`,
pattern 7). It can store deployed intent for such rebuilds, as with an
RMA: a device's records are saved into it when a caller asks (§6). The
records on the switch remain the authority for a switch in service.

The Abstract Topology contains Abstract Nodes. Each device entry in
`topology.json` specifies ports and steps. When the topology provisioner
processes a device, it creates an Abstract Node (`NewAbstract()`),
registers ports, and replays the topology steps. The Abstract Node's
intent DB and projection are populated entirely from the Abstract
Topology — no device contact needed.

```
Abstract Topology (topology.json)
    │
    │  for each device
    ▼
Abstract Node
    ├─ Intent DB:   populated from topology steps (via ReplayStep)
    └─ Projection:  rendered CONFIG_DB tables
```

This is not just naming — it's the object model. The Abstract Topology
is the container of Abstract Nodes, just as a real network contains real
devices. Topology operations (`intent tree --topology`, `intent drift
--topology`, `intent reconcile --topology`) operate on Abstract Nodes
derived from the Abstract Topology. Actuated operations (`intent tree`,
`intent drift`, `intent reconcile`) operate on Abstract Nodes
reconstructed from device intents.

Same node type, different intent source. The abstraction is the same in
both cases — the node does not hold actual device state. It holds intents
and their projection. (Device initialization is the one exception, §7.)

### Topology Mode: API-Authored Intents

Device intents in the Abstract Topology should be created via the API,
though hand-authoring `topology.json` steps directly is also supported.
In topology mode, the same API commands that operate on live devices
operate on Abstract Nodes instead:

```
newtron switch1 --topology device setup
newtron switch1 --topology vlan create 100
newtron switch1 --topology intent save
newtron switch1 --topology intent reconcile -x
```

The `--topology` flag selects how the node is constructed
(`ensureTopologyIntent` vs `ensureActuatedIntent`), not what the
operation does. The handler code is identical in both modes — it calls
`fn(node)` on whichever node the actor provides. The pipeline is the
same: Intent → Replay → Render → [Deliver]. Only the Deliver step
differs: skipped in topology mode (rendering is the point), executed
in actuated mode.

A build and a day-2 change use the same operations
(`docs/newtron-foundation-patterns.md`, pattern 6). A build starts from the steps in
`topology.json`, or from an empty abstract node. A day-2 change starts
from the device's own records. Same API, same commands, different mode.

The pipeline does not prescribe a workflow. When a change is saved to
`topology.json` is decided by the system that operates over newtron
(`docs/newtron-foundation-patterns.md`, pattern 2). Nothing in the pipeline saves by
itself (§6, "Save").

**A replaced switch** is a rebuild: a full reconcile in topology mode
replays the steps `topology.json` holds through the replacement device's
profile. It brings the switch to what was last saved to `topology.json`.
If the replacement is a different platform, the intents are identical —
only the rendering differs.

---

## 2. One Pipeline

At the node level, data flows through one pipeline:

```
Intent → Replay → Render → [Deliver]
```

**Node construction** (both topology and actuated modes):

1. **Intent source**: Intents come from topology.json steps or device
   NEWTRON_INTENT records.
2. **Replay**: `IntentsToSteps` → `ReplayStep` calls config methods. Each
   config method looks up what it needs in the node's current specs,
   generates entries, writes its intent record, and renders entries into
   the projection.
3. **Render**: `render(cs)` validates entries against the schema and
   updates the typed CONFIG_DB tables.
4. **Deliver** (optional): `cs.Apply(n)` for interactive, `ReplaceAll()`
   for a full Reconcile, `ApplyDrift()` for a delta Reconcile. Skipped
   during replay — rendering was the point.

**Within a single config method**, intent recording and entry generation
are fused — not sequential pipeline stages. The method-level contract:
by return, the intent DB and projection are both updated, and the
ChangeSet contains intent records (prepended) + config entries.

The caller decides what happens with the ChangeSet:
- **Replay** (`ReplayStep`): ChangeSet discarded. Rendering was
  the point.
- **Interactive** (`Execute`): `cs.Apply(n)` writes to Redis.
- **Reconcile**: full — the projection delivered via `ReplaceAll()`;
  delta — only the differences, via `ApplyDrift()`.

---

## 3. Three States, One Pipeline

The node exists in one of three states (`DESIGN_PRINCIPLES.md` §1). The
pipeline is the same in all three — only the intent source and the
authority differ. Some code comments still use this document's earlier
names for them, given in the second column.

| State | Earlier name | Intent source | Authority | Operations |
|-------|--------------|--------------|-----------|------------|
| **Offline** | topology offline | topology.json | topology.json | Tree, Drift (auto-connects), Reconcile (auto-connects), Save, Reload, Clear, Create/modify intents |
| **Connected** | topology online | topology.json | topology.json | Drift, Reconcile — for the length of that one call |
| **Actuated** | actuated online | device NEWTRON_INTENT | the device's own records | Tree, Drift, Reconcile (drift repair), Save, Mutate intents (drift guard: refuse if drifted) |

**Offline**: The abstract node is initialized from the
Abstract Topology (`topology.json`). New intents are created
via the API against the abstract node's intent DB. Save, when asked for,
writes them back to `topology.json`. No device connection.

**Connected**: The same topology-sourced abstract node, now with
transport connected. This state exists for a build or a rebuild: Reconcile
delivers the projection to the device, and Drift compares the projection
against the device. The device's own intent records are not read. There is
no drift guard, because a build replaces what the device held. The
connection is not kept between operations: at the start of the next
topology-mode operation `ensureTopologyIntent` disconnects the transport,
so that operations on the abstract node cannot reach the device.

**Actuated**: The abstract node is initialized from the device's
actuated NEWTRON_INTENT records. API mutations create/modify intents
which are delivered to the device. The device's records are the authority
on what is deployed. Save, when asked for, writes the device's current
intents to `topology.json`, replacing that device's steps there.

State transitions:
- **Offline → connected**: `ConnectTransport` adds the
  wire. Intent DB and projection unchanged. Enables Deliver/Reconcile.
- **Connected → offline**: `ensureTopologyIntent`, at the start of the next
  topology-mode operation, calls `DisconnectTransport`. Intent DB and
  projection unchanged.
- **Offline → actuated**: `ensureActuatedIntent` closes
  the offline node, creates a new one from device intents. **Guarded**:
  if the topology node has unsaved intents (CRUD mutations not yet
  written by Save), the transition is refused. The user must `intent
  save --topology` first, or `intent reload --topology` to discard them.
- **Actuated → offline**: `ensureTopologyIntent` closes
  the actuated node, creates a new one from `topology.json`. No guard
  needed — actuated intents live on the device and survive node
  destruction.

**Request modes.** A request selects how the actor prepares the node with
`?mode=`: `topology`, `loopback`, or neither, which the code calls `intent`
and which gives an actuated node. `topology` and `loopback` both give a
topology-sourced node with the transport disconnected, kept between
requests so that intents accumulate in it. They differ in two places:
Reload and Clear are accepted only with `mode=topology`, and the CLI's
`--loopback` flag always executes, since there is no device to protect.

Node construction:

| Source | Construction |
|--------|--------------|
| topology.json | `NewAbstract()` → `RegisterPort()` → `ReplayStep()` for each step |
| Device intents | `New()` → `ConnectTransport()` → read PORT + NEWTRON_INTENT from `sonic.Device.ConfigDB` → `RegisterPort()` → `IntentsToSteps()` → `ReplayStep()` for each step |

Both paths produce a Node whose intent DB and projection are populated.
The only difference is the source of steps fed into the replay loop.
After replay, operations, Save, Tree, Drift, and Reconcile all work
identically regardless of which source initialized the node.

---

## 4. Config Methods: Intent + Entry Generation

Each config method (CreateVLAN, ConfigureBGP, ApplyService, etc.) does two
things on the same ChangeSet:

1. **Writes intent**: `writeIntent(cs, op, resource, params, parents)` →
   `cs.Prepend()` puts the intent record first in the ChangeSet, and
   `renderIntent()` updates `configDB.NewtronIntent` immediately so
   subsequent intents can see parents.
2. **Generates entries**: `op()` runs preconditions → calls the config
   generator → `render(cs)` updates the projection.

In Redis delivery order, intent records arrive BEFORE config entries
(because `Prepend`). This means even the wire order is intent-first.
A removal is the mirror: `deleteIntent` appends the record's delete to the
ChangeSet, so the record is removed after the entries the operation
deletes. `deleteIntent` refuses, naming the dependents, when the record
still has children.

The config generators (`createVlanConfig`, `createSviConfig`, etc.) are
pure functions — they take parameters and return `[]sonic.Entry`. They have
no side effects. The intent management and rendering happen in the wrapping methods
and `op()`.

Intent-idempotency: each config method checks `n.GetIntent(resource)` at
the top. If the intent already exists, the method returns an empty ChangeSet.
This is checking the intent DB, not the projection or the device.

### Intent Records on the ChangeSet

NEWTRON_INTENT is newtron bookkeeping. Intent writes do NOT flow through
`op()`. Instead, `writeIntent`/`deleteIntent` directly call
`cs.Prepend`/`cs.Add`/`cs.Delete` on the same ChangeSet that the config
operation builds. Intent records are prepended so they reach Redis before
the CONFIG_DB entries they describe.

`renderIntent` updates `configDB.NewtronIntent` so subsequent
operations in the same episode can
read intent state (parent checks, idempotency guards, child enumeration).

What a record must hold (`DESIGN_PRINCIPLES.md` §20, §22): every value
that is unique to the record is stored in it, and every other value it
needs must be reachable from it — at its one authoritative source, or, for
cleanup, through the copy the record keeps. Each operation's `OpSpec`
(`op_registry.go`) declares which params the caller gives and which are
recorded copies. Replay passes what the operation's `Export` gives — the
caller params and, for a few operations, a recorded value that cannot be
worked out again — or every stored param where the operation declares no
`Export`; a value that comes from a definition is looked up again by the
operation. `TestOpRoundTrip` runs every operation, exports its record, replays
it, and requires the same intent DB and projection.

**State today.** The copy a record keeps for cleanup is rewritten from the
current specs on every projection rebuild, which is before every
operation. After a definition is edited the copy holds the new value, not
the value that was deployed, so it does not yet protect a cleanup
(`DESIGN_PRINCIPLES.md` §22; `DESIGN_PRINCIPLES_NEWTRON.md` §5, §22).

---

## 5. Rendering

`render(cs)` is the mechanism that updates the projection from a
ChangeSet:

```go
// Abridged: the bookkeeping of each row's prior fields is left out.
func (n *Node) render(cs *ChangeSet) error {
    if err := cs.validate(); err != nil {  // schema check every entry
        return err
    }
    for _, c := range cs.Changes {
        switch c.Type {
        case sonic.ChangeTypeDelete:
            n.configDB.DeleteEntry(c.Table, c.Key)
        case sonic.ChangeTypeReplace:
            // in-place replace: the row becomes exactly c.Fields
            n.configDB.DeleteEntry(c.Table, c.Key)
            n.configDB.ApplyEntries([]sonic.Entry{{Table: c.Table, Key: c.Key, Fields: c.Fields}})
        default: // add / modify
            // a modify is merged over the row's existing fields first
            n.configDB.ApplyEntries([]sonic.Entry{{Table: c.Table, Key: c.Key, Fields: fields}})
        }
    }
    return nil
}
```

The projection mirrors what the device will hold
(`DESIGN_PRINCIPLES.md` §43). An add carries a complete row. A modify is
delivered as an HSET, which merges into the row, so `render` merges it over
the row's existing fields. A replace becomes exactly the new fields. For a
live operation `render` also records each row's prior fields on the change
(`From`), which `Apply` uses to remove the fields a replace drops.

This runs on every path — replay, interactive, connected, offline. It is the
single mechanism that keeps the projection in sync with the intent DB.

### `op()` internals

1. **Precondition check** — reads the Node's own state to verify
   assumptions, never the device. Existence checks (`RequireVLANExists`,
   `RequireVRFExists`) check `n.GetIntent(resource)`.
   `RequireVTEPConfigured` reads the projection. Shared-resource checks
   (remaining users, membership) scan intents
   (§1 "What operational logic reads").
2. **Generate entries** — calls the config function's `gen()`. Returns
   `[]sonic.Entry`.
3. **Build ChangeSet** — wraps entries with metadata (device, operation,
   timestamp).
4. **render(cs)** — calls `cs.validate()` first (schema checks
   every entry, rejects invalid before touching projection). Then for each
   entry: add/modify updates configDB; replace sets the row to exactly the
   new fields; delete removes from configDB.
5. **Returns ChangeSet** — not yet applied to Redis.

After `op()` returns, the caller decides what happens:

- **Replay** (`ReplayStep`): nothing more. `render` already updated
  the projection. The ChangeSet is discarded — rendering was the point.
- **Interactive** (`Execute`): calls `cs.Apply(n)` — Redis HSET/DEL
  for each entry, one at a time in ChangeSet order (entries were
  pre-validated at render time) — then `cs.Verify(n)`.

---

## 6. Six Operations on Expected State

Every interaction with the Node's expected state is one of six operations.
Tree, Drift, Reconcile, and Save work in both topology and actuated modes.
Reload and Clear are topology-mode only.

### Tree

Read the intent DB → build intent DAG.

```go
func (n *Node) Tree() *spec.TopologyNode
```

No device interaction. Works in both modes — intents exist from topology
replay (topology mode) or device intent replay (actuated mode). Returns the ordered
intent steps that built the current expected state.

### Drift

Compare projection vs device → drift entries.

```go
func (n *Node) Drift(ctx context.Context) ([]sonic.DriftEntry, error)
```

1. If not connected: `ConnectTransport(ctx)`
2. `expected := n.configDB.ExportRaw()` — the projection
3. `actual := n.conn.Client().GetRawOwnedTables(ctx)` — transient read
4. `return sonic.DiffConfigDB(expected, actual, sonic.OwnedTables())`

No reconstruction. The projection IS expected state — export it directly.
Actual state is read transiently from Redis, never stored on the Node.

### Reconcile

Bring the device to the projection. One operation with a mode parameter:
full (below) or delta (next heading).

```go
func (n *Node) Reconcile(ctx context.Context, opts ReconcileOpts) (*ReconcileResult, error)
```

Full mode (`ReconcileOpts{Mode: "full"}`) delivers the whole projection:

1. If not connected: `ConnectTransport(ctx)`
2. Config reload (best-effort — the device reloads its saved
   `config_db.json`)
3. `PingWithRetry` — poll Redis until available after reload
4. Take the device lock directly, without the drift guard — removing drift
   is Reconcile's purpose
5. `configDB.ExportEntries()` → `ReplaceAll()` over the owned tables and
   NEWTRON_INTENT — atomic delivery
6. SaveConfig → persist to `/etc/sonic/config_db.json`
7. `EnsureUnifiedConfigMode` → restart bgp if switching to frrcfgd
8. Unlock

No separate "generate composite" step. The projection IS expected state,
already validated entry-by-entry at render time during intent replay.
`ExportEntries` + `ReplaceAll` deliver it to the device.

Factory fields (mac, platform, hwsku) survive because:
- ConfigReload restores them from `/etc/sonic/config_db.json`
- `ReplaceAll` only DELs keys for tables the Node manages

### Delta Reconcile

Patch only drifted entries — no config reload, no full rewrite.

```go
n.Reconcile(ctx, ReconcileOpts{Mode: "delta"})
```

1. If not connected: `ConnectTransport(ctx)`
2. Take the device lock directly, without the drift guard
3. Deliver intent records: `ExportIntentEntries()` → `ReplaceAll(intentEntries, ["NEWTRON_INTENT"])`
4. Compute drift: `ExportRaw()` vs `GetRawOwnedTables()` → `DiffConfigDB()`
5. `ApplyDrift(diffs)` — atomic TxPipeline: DEL extras, DEL+HSET missing/modified
6. SaveConfig → persist to `/etc/sonic/config_db.json`
7. `EnsureUnifiedConfigMode` → restart bgp if switching to frrcfgd
8. Unlock

Delta reconcile avoids the config reload and full table replacement. It is
appropriate when drift is small and a service disruption from config reload
is unacceptable. Full reconcile remains the authoritative path for initial
provisioning, a replaced switch, and resolving deep inconsistencies. No
promise is made that a reconcile, in either mode, is non-disruptive
(`docs/newtron-foundation-patterns.md`, pattern 7).

### Save

Write the node's current intent DB to the Abstract Topology.

Save runs only when a caller asks for it. newtron writes `topology.json`
"only when a workflow system asks", and "deciding when a change is saved to
`topology.json`" belongs to the system operating over newtron
(`docs/newtron-foundation-patterns.md`, pattern 2). There are two ways to ask:

- `intent save` — the save handler.
- `?persist=topology` on a write request — after the operation's function
  returns without error, `execute()` saves if the node has unsaved intents.

Both run `saveTopologyNow`, a composition: `Tree()` on the Node produces
the intent steps, then `SaveDeviceIntents()` writes them to
`topology.json`.

1. `Tree()` → ordered intent steps (the node's current intent DB)
2. `SaveDeviceIntents(device, steps)` → update topology.json + persist
   (that device's steps are replaced)

A save is how `topology.json` comes to store deployed intent for a
rebuild, as with an RMA. The two stores have two jobs
(`docs/newtron-foundation-patterns.md`, pattern 7): the records on the switch
support changing a switch while it runs and are the authority for a switch
in service; `topology.json` is used for a build or a rebuild. What a
rebuild delivers is what was last saved, so intent deployed after the last
save is not in it.

**A replaced switch**: When a device is replaced — possibly with a different
platform — a full Reconcile in topology mode replays the steps
`topology.json` holds through the new device's profile. Intents are platform-agnostic ("VLAN
100", "VRF CUSTOMER", "service transit on Ethernet0"). The config
generators produce the correct CONFIG_DB for whatever platform the
replacement device runs. The intents don't change — only the
rendering does.

### Reload (topology mode only)

Discard unsaved intent changes, reload from `topology.json`.

Destroys the current topology node and rebuilds from the persisted
Abstract Topology. Any CRUD mutations not yet saved are discarded.
The `unsavedIntents` flag is naturally false after reconstruction
(ReplayStep does not set it), which unblocks switching to actuated mode.

```
newtron switch1 --topology intent reload
```

Implementation: actor-level operation. The handler closes the current
node and rebuilds from topology.json:

```
closeNode()
node = net.BuildTopologyNode(device)
```

Returns error in actuated mode — actuated intents live on the device,
not in a discardable in-memory buffer.

### Clear (topology mode only)

Clear all intents, producing an empty node.

Creates a fresh abstract node with ports registered but no intents
replayed. The intent DB is empty, the projection contains only PORT
entries. Combined with other operations:

- **Clear + Save**: Persists empty steps to `topology.json` — the
  device's entry has no intents.
- **Clear + Reconcile**: Pushes an empty projection to the device —
  `ReplaceAll` with only PORT entries clears all other owned tables.
- **Clear + CRUD**: Build up intents from scratch on an empty node.

```
newtron switch1 --topology intent clear
newtron switch1 --topology intent save            # persist empty
newtron switch1 --topology intent reconcile -x    # wipe device
```

Implementation: actor-level operation. The handler closes the current
node and builds an empty topology node:

```
closeNode()
node = net.BuildEmptyTopologyNode(device)  // ports only, no step replay
```

Returns error in actuated mode — use reverse operations (`DeleteVLAN`,
`RemoveService`, etc.) to remove individual intents from a live device.

---

## 7. Device I/O: Transient Observation

All device interaction is layered on top of expected state via a transport
connection. Device reads are transient — they produce local values, never
modify the intent DB or projection. Two reads are not of this kind:

- **An actuated node reads its intent records from the device** — when it is
  built (`InitFromDeviceIntent`, which also registers the device's `PORT`
  rows) and again at the start of every operation (`RebuildProjection`).
  Reading the device's records is what actuation means.
- **Device initialization** (`ConnectForSetup`) loads the device's CONFIG_DB
  as its working state. It runs before any intent record exists, and it is
  the one path on which the projection is loaded from the device.

### ConnectTransport

SSH tunnel + Redis connection. **Projection stays unchanged.**

```
ConnectTransport(ctx)  →  conn ✓, intent DB unchanged, projection unchanged
```

Transport is additive — it enables device I/O without disturbing expected
state.

### Device I/O Operations

| Operation | What it does | Modifies intent DB? | Modifies projection? |
|-----------|-------------|--------------------|--------------------|
| **Apply** (`cs.Apply(n)`) | Write ChangeSet to Redis (HSET; HSET + HDEL for an in-place replace; DEL) | No | No (already rendered) |
| **Verify** (`cs.Verify(n)`) | Re-read from Redis, compare against ChangeSet | No | No |
| **Drift** (`Drift(ctx)`) | Read actual CONFIG_DB, diff against projection | No | No |
| **Observe** (`GetRoute`, `CheckBGPSessions`) | Read APP_DB/STATE_DB | No | No |

### Ping

Redis PING for connectivity check. Checks the wire without touching
expected state.

---

## 8. Lock

Lock acquires a distributed lock (Redis SETNX) for exclusive write access.
It does NOT refresh the projection from the device — the projection is
derived from intents, not from Redis.

**Transport guard**: Lock, Apply, and Unlock are no-ops when `n.conn == nil`
(no transport connection exists). This is not a dual code path — it is the
I/O boundary respecting the absence of a wire. The check is at the I/O
method level (`if n.conn == nil { return nil }`), not in callers. Callers
never branch on mode.

### Drift Guard (actuated mode)

In actuated mode, Lock performs a **drift guard** before allowing writes:
compute drift between the projection (expected CONFIG_DB derived from the
device's actuated intents) and the actual device CONFIG_DB. If drift is
non-empty, Lock returns an error — the write is refused.

Writing new intents on top of a drifted foundation is unsafe: preconditions
and config generators reason about the projection, but the device doesn't
match the projection. The new intent would be correct in theory but applied
to a device that has already diverged.

Drift has two forms, and the way back depends on the form
(`docs/newtron-foundation-patterns.md`, pattern 2; `DESIGN_PRINCIPLES.md` §21):

- **The switch no longer holds what its own records say it should hold.**
  It is reconciled: `Reconcile()` first (brings the device to the
  projection), then retry the write.
- **A deployed specification was changed**, other than the content of an
  object that follows the content-hashed approach. The change may be one
  the operator wants. Forcing the network to reconcile to it can be
  disruptive, so the guard refuses further writes and the operator decides:
  `Reconcile()`, and potentially disrupt users, or restore the original
  definition, after which the projection matches the device again and
  nothing is written. Restoring it errs on the side of not disrupting the
  production network.

**State today.** The guard makes one comparison, the projection against
the device, and the projection is computed from the records and the
*current* specs. A changed deployed specification therefore moves the
projection on every switch where it is deployed, and the guard reports it
as the same drift as a device that was edited. Nothing in the pipeline
tells the two forms apart, and the refusal names reconcile for both: it
does not say that a specification changed, or that restoring it is the
other way out. The content of a content-hashed
object is not yet left as deployed either: an edited filter moves the
expected object name for every service that uses it
(`DESIGN_PRINCIPLES_NEWTRON.md` §21, §25;
[`spec-diff-design.md`](spec-diff-design.md) describes designs for telling
the causes apart, none built).

The drift guard applies only in actuated mode because:
- **Offline**: No device exists — nothing to drift from.
- **Connected**: This state exists for a build or a rebuild, which replaces
  what the device held. There is no drift to find (the device may
  not yet match the topology).
- **Actuated**: Device intents are authoritative — the device
  SHOULD match its own intents. Drift is unexpected and must be resolved
  before mutation.

```
Lock(ctx)
  ├─ if n.conn == nil: return nil (transport guard)
  ├─ Acquire Redis SETNX
  ├─ if actuated mode and the node holds at least one intent record:
  │    ├─ expected := configDB.ExportRaw()
  │    ├─ actual := conn.GetRawOwnedTables(ctx)
  │    ├─ drift := DiffConfigDB(expected, actual, OwnedTables())
  │    └─ if len(drift) > 0: Unlock() + return error("device drifted from intents — reconcile first")
  └─ return nil
```

**A device with no intent records is rebuilt.** The guard does not run
when an actuated node holds no intent records: there is nothing to compare
the device against. Why the device holds none does not matter. It may be a
new switch, or someone may have deleted the `NEWTRON_INTENT` table. Either
way the path is a rebuild from `topology.json` (§6). If rows remain after
the rebuild that `topology.json` does not carry, a reconcile removes them.
No other change is possible on such a device: every record hangs off the
device record, so every operation is refused until `setup-device`, the
first step of a build, has written it.

Actor serialization ensures one writer per device. After writes,
`render(cs)` keeps the projection in sync. External CONFIG_DB edits
are drift — detected by `Drift()`, fixed by `Reconcile()`.

### RebuildProjection — Projection Freshness

Lock does not refresh the projection. Instead, the actor layer calls
`RebuildProjection(ctx)` in `execute()` (through the helper `rebuildNode`,
which discards the node if the rebuild fails) — the single entry point for
all operations (reads and writes). This runs BEFORE the operation
function, ensuring every operation sees fresh, authoritative state.

`RebuildProjection` re-resolves the node's specs, re-reads NEWTRON_INTENT
from the device (when connected), creates a fresh configDB, re-registers
ports, and replays all intents to reconstruct the projection from scratch:

```
RebuildProjection(ctx)
  ├─ resolveSpecs()                    ← the node's view of its specs, resolved now
  ├─ if connected: fresh intents := client.GetRawTable("NEWTRON_INTENT")
  ├─ else: intents := configDB.NewtronIntent (keep in-memory)
  ├─ ports := configDB.ExportPorts()
  ├─ configDB = NewConfigDB()          ← fresh projection, empty intent DB
  ├─ RegisterPort() for each port
  ├─ IntentsToSteps(intents) → topological sort
  ├─ ReplayStep() for each → intent DB + projection rebuilt
  └─ reconcileMemberACLPorts()         ← port lists of service ACLs, from the complete records
```

The intent DB starts empty and each replayed operation writes its own
record back. A step whose definition no longer resolves, or whose
preconditions no longer hold, is skipped and left out of the projection, so
what the device holds for it shows as drift (`DESIGN_PRINCIPLES.md` §20,
"Orphaned intents").

A node's view of its specs is resolved at the start of every operation and
never kept between operations (`DESIGN_PRINCIPLES.md` §7). Expected state
is therefore derived from the intent records and the current specs every
time, whatever external changes happened on the device. The drift guard
section above says what follows when a deployed specification has
changed.

RebuildProjection is idempotent and safe for both reads and writes.
For reads, it ensures the projection reflects the latest intents and the
current specs. For writes, it ensures preconditions check against that
state. The drift guard in Lock then compares this projection against the
actual device. A difference is an external CONFIG_DB edit, an interrupted
change, or — State today, above — a deployed specification that
changed.

### Execute — Write Path with Dry-Run Support

`Execute()` is the public write entry point — called by `connectAndExecute`
in the actor layer after `execute()` has already called `RebuildProjection`.
It wraps the write operation with Lock/Unlock and supports dry-run via
intent snapshot/restore:

```
Execute(ctx, opts, fn)
  ├─ Lock(ctx)               ← Redis SETNX + drift guard
  ├─ snapshot := SnapshotIntentDB()
  ├─ fn(ctx)                 ← config methods: writeIntent + render
  │
  ├─ if error or dry-run:
  │    ├─ RestoreIntentDB(snapshot)   ← intent DB restored to pre-fn state
  │    └─ pending = nil               ← ChangeSet discarded
  │    (dirty projection cleaned by next execute()'s RebuildProjection)
  │
  ├─ if opts.Execute:
  │    ├─ Commit(ctx)         ← cs.Apply(n) → Redis HSET/DEL, then cs.Verify(n)
  │    └─ unless opts.NoSave: save the device's configuration (`config save`)
  │
  └─ Unlock()
```

**Dry-run correctness**: `fn()` modifies the intent DB (via `writeIntent`)
and projection (via `render`). On dry-run, `RestoreIntentDB` puts the
intent DB back to its pre-fn state. The projection remains dirty, but
the NEXT call to `execute()` will call `RebuildProjection`, which
rebuilds the projection from the (now-restored) intent DB. Between
operations, actor serialization ensures no concurrent access to the
dirty projection.

**Three operation flows in the actor:**

| Flow | Actor method | Pattern |
|------|-------------|---------|
| Read | `connectAndRead` | execute → RebuildProjection → Ping → fn |
| Write | `connectAndExecute` | execute → RebuildProjection → Execute(Lock → snapshot → fn → commit → Unlock) |
| Dry-run | `connectAndExecute` | execute → RebuildProjection → Execute(Lock → snapshot → fn → restore → Unlock) |

All three go through `execute()` — the ONE entry point. Mode dispatch
(`ensureActuatedIntent` / `ensureTopologyIntent` /
`ensureLoopbackIntent`) happens once in `execute()`, not in callers. After
the operation's function returns without error, `execute()` also runs the
`?persist=topology` save when the request asked for it (§6, "Save").

### Crash Recovery via Drift Guard + Reconcile

The drift guard and Reconcile handle a crash at any point of a write. A
crash leaves the device short of what its records say, whether the
interrupted operation was adding entries or removing them:

| Crash scenario | What's on device | InitFromDeviceIntent result | Resolution |
|---|---|---|---|
| Intent written, entries partially applied | NEWTRON_INTENT exists, some CONFIG_DB entries | Projection includes intent's entries | Drift guard detects gap → Reconcile pushes full projection |
| Intent not written (crash before any Redis write) | Nothing changed | Projection unchanged | No drift, no action needed |
| All entries applied, intent exists (crash before delete) | Full CONFIG_DB entries + intent | Projection matches | No drift — intent was fully applied |
| Removal interrupted: some entries deleted, the record still present (its delete comes last, §4) | NEWTRON_INTENT exists, some CONFIG_DB entries gone | Projection includes the intent's entries | Drift guard detects gap → Reconcile restores the entries; the removal is then run again |

In every case:
1. `InitFromDeviceIntent` replays whatever NEWTRON_INTENT records exist
   on the device → projection reflects the declared intents
2. **Drift guard** in `Lock()` compares projection against actual
   CONFIG_DB → if they differ, Lock refuses writes
3. **Reconcile** pushes the full projection → device matches intents.
   For an interrupted addition this completes it; for an interrupted
   removal it restores what the removal had deleted
4. If the user wants to undo the partially-applied intent, or to finish
   the interrupted removal, they call the normal reverse operation
   (`DeleteVLAN`, `RemoveService`, etc.)

NEWTRON_INTENT records serve as the persistent state that crash recovery
needs — they record which operations are applied to which resources, with
the values unique to each. The projection derived from these intents and
the current specs IS the expected state. Drift detects when device ≠
projection. Reconcile fixes it. (When a deployed specification has changed
since, the projection is no longer what was applied: see "State today"
under the drift guard above.)

**Prepend ordering is load-bearing for crash recovery.** `writeIntent`
uses `cs.Prepend()` to place the NEWTRON_INTENT record before config
entries in the ChangeSet. When `cs.Apply` writes to Redis, the intent
record reaches the device first. This ordering is not a wire-format
convention — it is a deliberate crash-recovery property:

- **Intent survives, entries partially applied** (crash mid-Apply):
  The NEWTRON_INTENT record exists on the device because it was written
  first. `InitFromDeviceIntent` replays it → projection includes all
  entries the intent would produce → drift shows **missing records**
  (entries the projection expects but the device doesn't have) →
  Reconcile completes delivery.

- **Intent does not survive** (crash before any Redis write): Nothing
  reached the device. Projection unchanged, no drift, no action needed.

- **Orphaned entries without intent** (impossible with Prepend ordering,
  but possible if ordering were reversed): Config entries on the device
  with no NEWTRON_INTENT claiming them → drift shows **additional
  records** (entries the device has but the projection doesn't expect)
  → Reconcile removes them.

After a crash, the two drift kinds carry implicit signal: **missing
records** mean an intent exists and its entries do not all — an addition
that did not finish, or a removal that did not; Reconcile brings the
entries back to what the record says. **Additional records** mean no
intent claims them — Reconcile cleans them up. Prepend ordering on a
write, and the record's delete coming last on a removal (§4), ensure that
entries on the device are always accompanied by the intent that created
them. This eliminates the ambiguous case where entries exist without that
intent.

---

## 9. Data Representations

Data exists in three forms as it moves through the system:

| Form | Where | Purpose |
|------|-------|---------|
| Intent record | `configDB.NewtronIntent` | Primary state — what should be configured |
| Typed struct | `configDB.VLAN`, `configDB.VRF`, etc. | Projection — rendered from intent replay |
| `map[string]string` | Redis hashes, `Entry.Fields` | Wire format — what Redis speaks |

Three mechanisms bridge these:

| Mechanism | Direction | Where it runs |
|-----------|-----------|---------------|
| `configTableHydrators` | wire → struct | `render` (all paths), `GetAll` (device read) |
| `structToFields` | struct → wire | `ExportEntries` (within Drift/Reconcile) |
| `schema.Validate` | wire → pass/fail | `render` (all paths, both modes) |

### Hydration Registry

`configTableHydrators` is the central bridge. Every path that populates
a ConfigDB struct goes through this registry:

- **Render path**: `render` calls it to update configDB after each
  operation (both modes). A hydrator *reassigns* its row from the fields
  it is handed, so an entry must carry the complete row; `render` merges
  an in-place modify against the current row before hydrating it, so a
  partial update cannot drop the fields it omits (mechanics in
  `device-lld.md` §3.3; the rule and its rationale in
  `DESIGN_PRINCIPLES_NEWTRON.md` §48)
- **Device read**: `GetAll` calls it when loading `sonic.Device.ConfigDB`
  (the actual-state cache used by `InitFromDeviceIntent` to extract intents)

The reverse direction (`structToFields`) is reflection-based — it reads
json tags from struct definitions. It runs when `ExportEntries` or
`ExportRaw` serializes configDB for delivery or comparison.

### Schema Validation

Validation runs at render time — before any entry enters the
projection — on all paths. If a config function produces an invalid entry,
the error is caught before the projection, before Redis, before delivery.

`cs.Apply(n)` does NOT re-validate — entries were validated when they
entered the projection. `Reconcile` does not re-validate — entries were
validated during intent replay.

---

## 10. End-to-End Traces

### Interactive: `newtron -D switch1 vlan create 100`

```
CLI parses command
  │
  ▼
NodeActor.execute(ctx, fn)
  │
  ├─ ensureActuatedIntent(ctx)
  │    └─ InitFromDeviceIntent → intent DB + projection populated
  │
  ├─ rebuildNode(ctx) → RebuildProjection(ctx)
  │    └─ Resolve specs → re-read NEWTRON_INTENT from Redis → fresh configDB
  │       → ReplayStep each
  │       (projection now reflects latest device intents and current specs)
  │
  └─ fn() → connectAndExecute → node.Execute(ctx, opts, fn)
       │
       ├─ Lock(ctx)
       │    ├─ Redis SETNX
       │    └─ Drift guard (actuated): projection vs actual → must be clean
       │
       ├─ snapshot := SnapshotIntentDB()
       │
       ├─ fn(ctx) → node.CreateVLAN(100, opts)
       │    │
       │    ├─ GetIntent("vlan|100") → nil (not yet created)
       │    │
       │    ├─ op("create-vlan", ...)
       │    │    ├─ precondition: VLAN ID within 1–4094 ✓
       │    │    ├─ gen(): createVlanConfig(100, opts) → []Entry
       │    │    ├─ buildChangeSet(entries)
       │    │    └─ render(cs) → projection updated
       │    │
       │    ├─ writeIntent(cs, "create-vlan", "vlan|100", params, ["device"])
       │    │    ├─ cs.Prepend() → intent entry first in ChangeSet
       │    │    └─ renderIntent → intent DB updated
       │    │
       │    └─ return ChangeSet
       │
       ├─ if opts.Execute:
       │    ├─ Commit(ctx) → cs.Apply(n) → Redis HSET
       │    │    (NEWTRON_INTENT first, then the VLAN's entries)
       │    │    → cs.Verify(n)
       │    └─ save the device's configuration (unless opts.NoSave)
       │
       ├─ if dry-run:
       │    └─ RestoreIntentDB(snapshot) → intent DB restored
       │       (dirty projection cleaned by next execute()'s RebuildProjection)
       │
       └─ Unlock()
```

### Topology Reconcile: `newtron switch1 --topology intent reconcile -x`

Topology mode defaults to **full** reconcile (config reload + ReplaceAll). Pass
`?reconcile=delta` (or the equivalent CLI flag) to use delta reconcile instead
(DiffConfigDB → ApplyDrift, no reload) — useful when re-applying intents to a
running device without disrupting traffic.

```
CLI parses command
  │
  ▼
NodeActor.execute(ctx, fn)
  │
  ├─ ensureTopologyIntent()
  │    │    (a topology-sourced node already cached is reused, with its
  │    │     transport disconnected; otherwise it is built as below)
  │    │
  │    ├─ NewAbstract(src, "switch1", topology, resolver)
  │    │    intent DB = empty, projection = empty
  │    │
  │    ├─ RegisterPort("Ethernet0", fields)
  │    │    projection: PORT["Ethernet0"] populated
  │    │
  │    ├─ ReplayStep: setup-device
  │    │    └─ SetupDevice(ctx, opts)
  │    │         ├─ writeIntent → intent DB: "device" added
  │    │         ├─ op() → render → projection updated
  │    │         └─ ChangeSet discarded (replay)
  │    │
  │    └─ ReplayStep: apply-service on Ethernet0
  │         └─ iface.ApplyService(ctx, "transit", opts)
  │              ├─ writeIntent → intent DB: "interface|Ethernet0" (identity),
  │              │    "interface|Ethernet0|service" (binding) added
  │              ├─ sub-operations each: op() → render → projection updated
  │              └─ ChangeSet discarded (replay)
  │
  ├─ rebuildNode(ctx) → RebuildProjection(ctx)
  │    └─ Resolve specs → no conn → uses in-memory intents → rebuild
  │       projection (same result on a fresh topology node, but structurally
  │       consistent with all paths)
  │
  └─ fn() → Reconcile(ctx)
       │
       ├─ ConnectTransport(ctx) → SSH + Redis (projection unchanged)
       ├─ ConfigReload (best-effort)
       ├─ PingWithRetry
       ├─ Take the device lock directly (Reconcile never runs the drift guard)
       ├─ configDB.ExportEntries() → []Entry (pre-validated at render time)
       │    └─ ReplaceAll() → DEL stale + HSET all (MULTI/EXEC atomic)
       ├─ SaveConfig
       ├─ EnsureUnifiedConfigMode
       └─ Unlock
```

### Intent Drift: `newtron switch1 intent drift`

```
CLI parses command
  │
  ▼
NodeActor.execute(ctx, fn)
  │
  ├─ ensureActuatedIntent(ctx)
  │    └─ InitFromDeviceIntent → intent DB + projection from device intents
  │
  ├─ rebuildNode(ctx) → RebuildProjection(ctx)
  │    └─ Resolve specs → re-read NEWTRON_INTENT from Redis → fresh configDB
  │       → ReplayStep each
  │       (catches any intents written by other actors since last operation)
  │
  └─ fn() → connectAndRead → Ping(ctx) + Drift(ctx)
       │
       ├─ expected := configDB.ExportRaw()    ← the projection
       ├─ actual := conn.GetRawOwnedTables()  ← transient read from Redis
       └─ return DiffConfigDB(expected, actual, OwnedTables())
```

---

## 11. Relation to the Design Principles

This document traces how the code carries out rules that
`DESIGN_PRINCIPLES.md` states, and it states the pipeline's own rules: what
happens, in what order, and through which entry point. It does not
supersede any principle. `docs/newtron-foundation-patterns.md` stands above both.
Where this document and a principle differ, stop and resolve the
difference (`docs/ai-instructions.md` §20). Neither document settles it
on its own, and work that depends on either waits until the two agree.

| This document | Principle it traces (`DESIGN_PRINCIPLES.md`) |
|---------------|----------------------------------------------|
| §1 intent DB and projection; what operational logic reads | §1 The Node; §5 Specs Are Intent; The Intent DB Is Authority |
| §3 three states | §1 The Node; §2 Three Properties of One Code Path |
| §4 intent records on the ChangeSet; what a record must hold | §19 Unified Intent Model; §20; §22 What a Record Holds |
| §5 render and schema validation | §13 Prevent Bad Writes; §43 In-Place Update Is Delivered In Place |
| §6 drift and reconcile | §21 Expected State Is Derived; §10 Delivery Over Generation |
| §6 Save, `topology.json` | `docs/newtron-foundation-patterns.md`, patterns 2 and 7 |
| §7 device I/O | §4 SONiC Is a Database; §14 Verify Your Writes |
| §8 lock, drift guard, crash recovery | §5; §19; §31 Node as Device Isolation Boundary |
| §8 RebuildProjection | §7 "The view is derived, never kept"; §20 |

Two places in this document carry a "State today" note, each beside the
rule the code does not yet meet:

- §4 — the copy a record keeps for cleanup is rewritten at every rebuild.
- §8, drift guard — the two forms of drift are not told apart, and a
  content-hashed object is not left as deployed.

---

## 12. Glossary

| Term | Definition |
|------|-----------|
| **Abstract Topology** | The topology.json spec — network-level intent declaring what devices, ports, and steps should exist. Container of Abstract Nodes. |
| **Abstract Node** | A Node whose intent DB and projection are populated from intent replay, not loaded from a device's CONFIG_DB. Used in both topology and actuated modes (§3, "Node construction"). |
| **Intent** (intent record) | A NEWTRON_INTENT record: one operation applied to one resource, with the values unique to it. The records on a device are its *deployed intent*; the spec files are the *intent specification* |
| **Intent DB** | The collection of intents in `configDB.NewtronIntent` |
| **Projection** | The typed CONFIG_DB tables derived by replaying the intents with the node's current specs. The principles also call it *expected state* or *expected configuration*; the device's CONFIG_DB is the *actual configuration* |
| **Render** | Update the projection from a ChangeSet (validate + apply entries) |
| **Replay** | Execute a config function for an intent, producing entries that get rendered |
| **Drift** | Difference between projection (expected) and device (actual). It has two forms with different ways back (§8) |
| **Reconcile** | Eliminate drift between projection and device. Two modes: **full** (config reload + ExportEntries → ReplaceAll) and **delta** (DiffConfigDB → ApplyDrift, no reload). |
| **Save** | Write the node's current intent DB to `topology.json`. Runs only when a caller asks (`intent save`, or `?persist=topology` on a write) |
| **Reload** | Discard unsaved topology changes, rebuild from `topology.json` — topology mode only |
| **Clear** | Delete all intents, produce an empty node with ports only — topology mode only |
| **RebuildProjection** | Re-resolve the node's specs, re-read intents (from device when connected, from memory when offline), create fresh configDB, replay all intents. Called in `execute()` before every operation |
| **Execute** | Public write entry point: Lock → snapshot → fn → commit-or-restore → Unlock. Supports dry-run via intent snapshot/restore |
| **Offline / Connected / Actuated** | The three states of a node (§3) |
| **Loopback mode** | A request mode (`?mode=loopback`): a topology-sourced node with no device connection, for testing configuration offline (§3) |
| **Transport** | SSH + Redis connection layered on top of expected state |
