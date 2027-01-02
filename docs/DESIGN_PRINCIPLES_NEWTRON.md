# Design Principles — newtron Reference

**Who this is for.** This document is written primarily for coding agents
that develop and extend newtron. It is the companion to
[`DESIGN_PRINCIPLES.md`](DESIGN_PRINCIPLES.md), which states each principle,
and to [`newtron-foundation-patterns.md`](newtron-foundation-patterns.md), which states what those
principles serve.

**What this document is, and is not.** `DESIGN_PRINCIPLES.md` owns every
principle: the rule, its reasons and its limits. This document does not
restate them. For each principle it gives only what is specific to newtron's
code: which package, type, function, table or test carries the principle
out, the SONiC mechanics involved, and where today's code falls short of it.
Where the two documents seem to differ on a rule, `DESIGN_PRINCIPLES.md` is
right and this document has a defect.

**How each section is laid out.**

- A line naming the section of `DESIGN_PRINCIPLES.md` that holds the
  principle. Sections 43 to 45 have no counterpart there: they are
  mechanisms of newtron's implementation, and say so.
- **In newtron:** the code and tables that carry it out.
- **State today:** only where the code does not yet do what the principle
  asks.

Section numbers here are cited from comments throughout the code (`§27`,
`§15`, `§46`, …). They are stable and are not renumbered. The mapping to
`DESIGN_PRINCIPLES.md` is the **Universal §** column of the summary table at
the end, and `pkg/conformance` (`TestPrinciplesCrosswalk`) checks it.

**Names used here.** *Intent specification* = the spec files. *Deployed
intent* = the `NEWTRON_INTENT` records on a device. *Expected configuration*
= what newtron computes a device should hold; in the code this is the
*projection*. *Actual configuration* = the device's CONFIG_DB. Code names
appear in `code font` and were checked against the code when this document
was written; a name that no longer exists is a defect in this document, not
a licence to create it.

---

# Part I: The Central Mechanism

## 1. The Node — Intent and Reality in One Object

*Principle: `DESIGN_PRINCIPLES.md` §1.*

**In newtron.** The type is `Node` in `pkg/newtron/network/node`. Its
expected configuration is the field `configDB`, a typed in-memory copy of
CONFIG_DB that is never loaded from the device and never saved.

| State | How the Node is set up | Where its intents come from | Drift check |
|---|---|---|---|
| Offline | `NewAbstract` — empty projection, no device | the steps in `topology.json` and the operations of the session | none; there is no device |
| Connected | as offline, plus `ConnectTransport` | the same | none — this state exists for a build or a rebuild, which replaces what the device held |
| Actuated | `InitFromDeviceIntent` | the device's own `NEWTRON_INTENT` records | yes |

- `RebuildProjection` recomputes the projection from the Node's current
  intents by replaying them through the same operation methods
  (`RebuildProjectionFromIntents` → `replaySteps`). It runs at the start of
  every unit of work. In the server that is `NodeActor.rebuildNode`, called
  from `NodeActor.execute`.
- The drift check is in `Node.Lock`. After taking the device lock it
  compares the projection with the device's owned tables (`DiffConfigDB`)
  and refuses with "device drifted from intents" when they differ. It runs
  only when the Node was set up from the device's records and those records
  are not empty.
- `Reconcile` takes the lock directly and skips the check, because removing
  drift is its purpose.
- A build runs the same operation methods as a single change: the server
  replays the topology steps onto a Node and `Reconcile` delivers the
  result.

## 2. Three Properties of One Code Path

*Principle: `DESIGN_PRINCIPLES.md` §2.*

**In newtron.**

- **Preview equals execution.** An operation returns a `ChangeSet`; the same
  object is shown for a dry run and passed to `ChangeSet.Apply` for an
  execution (§11). This holds within one request.
- **Offline provisioning.** The topology steps are replayed through the same
  operation methods a single change uses, onto a Node made by `NewAbstract`.
- **Drift detection.** `Node.Drift` compares the projection with the device
  through `DiffConfigDB`, the same comparison the drift check uses.

## 3. The Enforcement Contract

*Principle: `DESIGN_PRINCIPLES.md` §3.*

**In newtron.** A simple operation goes through `Node.op`: it runs the
operation's `PreconditionChecker`, calls the function that builds the
entries, wraps them in a `ChangeSet`, and calls `render`, which validates
every entry against the schema and applies it to the projection. A composite
such as `ApplyService` builds its own `ChangeSet` and calls `render` itself;
`op`'s own comment directs composites to do so.

What each new operation must still bring with it:

- its entries in dependency order (§18);
- its opposite, declared as `Inverse` in its `OpSpec` in `op_registry.go`
  (§15);
- its intent record, written with `writeIntent` (§19);
- a schema entry for any new table or field (§13);
- a step in `TestOpRoundTrip` (§20).

---

# Part II: The Domain Model

## 4. SONiC Is a Database — Treat It as One

*Principle: `DESIGN_PRINCIPLES.md` §4.*

**In newtron.** The device layer is `pkg/newtron/device/sonic`. It reaches
the device's Redis through an SSH tunnel with a Go Redis client.

| SONiC database | Number | What newtron does with it |
|---|---|---|
| CONFIG_DB | 4 | reads and writes configuration; holds `NEWTRON_INTENT` |
| APP_DB | 0 | reads routes |
| ASIC_DB | 1 | reads the forwarding objects programmed through SAI |
| STATE_DB | 6 | reads operational state; holds the device lock |

Shell commands on the device are the exception, in two kinds:

- **Inherent** — the action is not configuration and has no database form:
  saving the configuration (`SaveConfig`), reloading it (`ConfigReload`),
  restarting a service.
- **Temporary** — the database could carry it and does not yet. Each call
  site is tagged:

  ```go
  // CLI-WORKAROUND(id): <what this does>.
  // Gap: <what Redis/SONiC lacks>.
  // Resolution: <what upstream change would eliminate this>.
  ```

Before adding a shell call, check whether a database path exists and use it
if it does. If none exists and the action is configuration, tag the call as
a temporary workaround. An inherent call carries no tag.

## 5. Specs Are Intent; The Intent DB Is Authority

*Principle: `DESIGN_PRINCIPLES.md` §5.*

**In newtron.**

- **Deployed intent** is the `NEWTRON_INTENT` table in the device's
  CONFIG_DB, one row per record. Operations write it only through
  `writeIntent` and `deleteIntent` (`intent_ops.go`); a reconcile delivers
  the whole set (§21).
- **Preconditions and "already done" checks read the Node's own state**:
  the intent records through `GetIntent`, the projection, or the node's
  resolved values. For example `RequireACLTableExists` asks whether the
  record `acl|<name>` exists. None reads the device's CONFIG_DB.
- **The drift comparison covers owned tables only** (`OwnedTables`). It
  skips `NEWTRON_INTENT`, `NEWTRON_HISTORY`, `PORT` and `DEVICE_METADATA`
  (`excludedFromDrift`), and it checks that each expected field is present
  with the expected value; it does not notice an extra field on a row.
- **Preparing a device** is `newtron <device> init` (`InitDevice`), the one
  operation that reads the device's CONFIG_DB before any record exists. This
  is the prerequisite newtron requires of a device, and it is not the node's
  baseline, which is `setup-device` (§17). newtron requires unified BGP
  configuration mode, where CONFIG_DB entries reach FRR through SONiC's own
  programs, and puts the device in it (`EnsureUnifiedConfigMode`).
- **No brownfield.** on a device it manages, newtron owns every table in the
  ownership map of §27 (for `PORT`, only the fields it sets).

**State today.** The values a reverse operation needs from a higher level
are copied into the record as a safeguard for cleanup, but the copy is
rewritten from the current specification whenever the projection is rebuilt,
and a record whose definition has been deleted is left out of the rebuilt
set. So today the copy does not protect a cleanup after a specification was
edited or deleted (`DESIGN_PRINCIPLES.md` §22).

## 6. The Interface Is the Point of Service

*Principle: `DESIGN_PRINCIPLES.md` §6.*

**In newtron.** The type is `Interface` (`interface.go`). Operations scoped
to an interface are methods on it: `ApplyService`, `RemoveService`,
`RefreshService`, `ConfigureInterface`, `UnconfigureInterface`, `BindQoS`,
`UnbindQoS`, `BindACL`, `UnbindACL`, `AddBGPPeer`, `RemoveBGPPeer`,
`SetProperty`, `ClearProperty`.

Among an interface's records (all but the first are written and removed on
their own):

| Record key | What it is |
|---|---|
| `interface\|<name>` | the interface's identity; created by the first operation on it and removed with its last record |
| `interface\|<name>\|service` | the service bound to it |
| `interface\|<name>\|vlan\|<id>` | one VLAN membership, tagged or untagged |
| `interface\|<name>\|routed` | its routed configuration |
| `interface\|<name>\|qos` | its QoS binding |
| `interface\|<name>\|acl\|<direction>` | an ACL bound to it, `ingress` or `egress` |

- **One author of L3 per interface.** A routed configuration and a routed
  service refuse each other on the same interface.
- **Interface kinds.** What a physical port, a PortChannel, a VLAN interface
  and a loopback may each carry is declared in `interface_kind.go`, and
  operations refuse what the kind does not allow. Two rules that come from
  SONiC: a PortChannel's L3 configuration lives in `PORTCHANNEL_INTERFACE`,
  not `INTERFACE`; QoS binds to physical ports only, never to a PortChannel
  or a VLAN interface (RCA-051).
- **A PortChannel member** gives up its own L2 and L3 configuration to the
  PortChannel; configuring the member directly is refused.
- **An IRB service** is applied on the VLAN interface. Its filter and QoS
  rows are placed on the VLAN's member ports, worked out from the binding
  and the membership, and are not recorded per port
  (`docs/newtron/irb-service-redesign.md` §3–§7).

## 7. Definition Is Network-Scoped; Execution Is Device-Scoped

*Principle: `DESIGN_PRINCIPLES.md` §7.*

**In newtron.**

- **What can be overridden.** Seven kinds of definition are held at network,
  zone and node level, the lower level winning: services, filters, IP-VPNs,
  MAC-VPNs, QoS policies, route policies and prefix lists
  (`OverridableSpecs` in `pkg/newtron/spec/types.go`). The SSH login
  (`SSHCredentials`) resolves the same way. Platforms are global only.
- **A node's view is resolved at the start of every operation** by
  `Network.ResolveNodeSpecs`, inside `RebuildProjection`, and is not kept
  between operations. There is no per-node snapshot and no fallback lookup.
- **A published definition is never edited in place.** Every write edits a
  copy and publishes it whole: `Loader.MutateZoneSpec`,
  `Loader.MutateNodeSpec`, `withWriteTarget`, `withSSHTarget`,
  `applyTopology`. `SaveDeviceIntents` edits a device's topology steps in
  place; no node's view reads those.
- **Scoped writes.** The create, update and delete routes for definitions
  take an optional `scope` (`network`, `zone` or `node`) and
  `scope_instance`. Absent scope means network.
- **The network floor.** A definition may exist at zone or node level only
  if one of the same name exists at network level. So references are checked
  at network level only; deleting an override is always allowed; deleting a
  network-level definition is refused (`*util.ConflictError`, HTTP 409)
  while another definition refers to it or an override sits below it; deleting a zone
  or node that still holds overrides is refused.
- **In newtrun**, a step that works on definitions calls the client directly
  and has no `devices:` field.

- **A deployed definition.** newtron does not stop an edit or a deletion of
  a definition that is deployed; the order to keep is to remove the service first,
  or to define a new one and migrate to it, and keeping to it belongs to the
  systems above newtron (`DESIGN_PRINCIPLES.md` §5, §7). `DeleteService`, for example, refuses
  on the grounds given above and not because the service is deployed. What newtron does:
  after such an edit the affected devices read as drifted, and it resists
  further change on them. (The content of a content-hashed object is meant
  to be the exception; today newtron resists on that too, §25.)

## 8. Scope Boundaries — What newtron Owns

*Principle: `DESIGN_PRINCIPLES.md` §8.*

**In newtron.**

- **Three engines, one server program.** `bin/newt-server` runs newtron
  (devices and specifications), newtlab (the virtual lab) and newtrun (test
  runs) on one port. They remain three engines with separate data and
  separate route prefixes. Each has its own route prefix: `/newtron/v1/`, `/newtlab/v1/`,
  `/newtrun/v1/`. They call each other over HTTP, not in process.
- **Who owns what.**

  | Data | Owner | Others reach it through |
  |---|---|---|
  | `network.json`, `topology.json`, `nodes/*.json`, `zones/*.json`, and the platform definitions | newtron | `/newtron/v1/networks/...` |
  | lab state (`LabState`, `NodeState`, `LinkState`) | newtlab | `/newtlab/v1/labs/...` |
  | test-run state | newtrun | `/newtrun/v1/runs/...` |

  Opening another engine's files is the violation.
- **One device per operation.** The server keeps one `NodeActor` per device,
  under a `networkEntity` per network. An orchestrator works on several
  devices by making several calls; newtron runs no multi-device sequence of
  its own.
- **Every consumer uses the HTTP API**: the CLI (`cmd/newtron`), newtrun,
  newtlab and newtcon. The first three share the public types and the HTTP
  client (`pkg/newtron/client`) with the server.
- **A device's SSH port** in a lab is newtlab's allocation, resolved from
  newtlab when newtron connects. Its management address on real hardware is
  the node specification's own `mgmt_ip`.
- **Two things newtron writes only when asked:** an audit log per network
  at `networks/<network>/audit/audit.log`, and a device's intents saved into
  `topology.json` so a rebuild can restore them.

**State today.** The server, the HTTP client and newtrun each import a few
names from newtron's internal packages (§33).

---

# Part III: The Opinions

## 9. The Opinion Is in the Pattern

*Principle: `DESIGN_PRINCIPLES.md` §9.*

**In newtron.** Each primitive has one implementation, in the file that owns
its tables (§27): one place to create, read, change and remove a VLAN, a
VRF, an ACL and so on. A composite such as `ApplyService` calls those
functions and never builds their entries itself.

Opinions newtron holds today:

- BGP is eBGP throughout: the underlay peers hop by hop on interface
  addresses, the overlay peers loopback to loopback (RCA-026).
- A service's BGP neighbours share a peer group named after the service;
  underlay peers do not use one (§26).
- A VRF is named after the service that creates it: `Vrf_<SERVICE>` when
  shared, `Vrf_<SERVICE>_<suffix>` when per interface. The service name is
  limited so that the VRF name fits the kernel's 15-character limit on
  interface names (RCA-052).
- A service's filter becomes a content-hashed ACL (§25).
- An ACL exists in two forms that are kept apart: the standalone ACL, filled
  rule by rule through the primitives, and the content-hashed ACL of a
  service's filter.

**State today.** Nothing yet stops a standalone ACL operation from acting on
a content-hashed ACL. `AddACLRule` checks only that a record exists for the
named ACL.

## 10. Delivery Over Generation

*Principle: `DESIGN_PRINCIPLES.md` §10.*

**In newtron.**

| Guarantee | Where it is done |
|---|---|
| Validated against the schema | `render` validates each entry against `schema.go` before it enters the projection, in every state. `ChangeSet.Apply` does not validate again: nothing reaches a `ChangeSet` that is delivered without having passed `render` (§13) |
| Applied in order | a single operation: `ChangeSet.Apply` writes entry by entry (`SetWithReply`, `DeleteWithReply`), stops at the first failure and records what landed in `DeviceOps`. A reconcile: one Redis transaction (`TxPipeline`) |
| Verified by reading back | `ChangeSet.Verify` re-reads what was written and compares (§14) |
| Reversible | each operation's opposite is named in the registry (§15) |

The intent record is the first entry in an operation's `ChangeSet`, so it is
written before the rows it explains; a record being removed is deleted last.

---

# Part IV: The Delivery Contract

## 11. The ChangeSet Is the Universal Contract

*Principle: `DESIGN_PRINCIPLES.md` §11.*

**In newtron.** The type is `ChangeSet` (`changeset.go`): an ordered list of
changes (`sonic.ConfigChange`), each with a table, a key, a type, the new
fields, and for a replace the fields the row held before.

| Change type | Meaning | How it is delivered |
|---|---|---|
| add (`ChangeAdd`) | a new row | `HSET` |
| modify (`ChangeModify`) | some fields of an existing row | `HSET` of those fields; the projection merges them into the row it already holds, as the device does |
| replace (`ChangeReplace`) | a row that must become exactly the new fields | see §48 |
| delete (`ChangeDelete`) | a row removed | `DEL` |

- `ChangeSet.Apply` writes it; `ChangeSet.Verify` reads back what was
  written and compares the final state of each key.
- **A removal and re-creation is written as a delete followed by an add**
  (`cs.Deletes` then `cs.Adds`). Redis `HSET` merges into an existing row
  and does not remove old fields, so without the `DEL` old fields would
  remain, and the device's programs would never see the removal they need
  in order to clean up. `Apply` keeps that order.
- **An edit that keeps the row present is written with `cs.Replace`**
  (§48). Which of the two is meant is the calling operation's choice; the
  apply layer does not guess.

## 12. Dry-Run by Default at the External Interfaces

*Principle: `DESIGN_PRINCIPLES.md` §12.*

**In newtron.** A write through the CLI previews unless `-x` is given. A
write through the HTTP API previews unless the request says to execute. In
both cases the operation runs in full against the projection, returns its
`ChangeSet`, and then the Node's intents are put back as they were
(the public `Node.Execute` takes a snapshot of the intent records before the operation and restores it after a dry run or an error), so a
preview leaves nothing behind.

## 13. Prevent Bad Writes, Don't Just Detect Them

*Principle: `DESIGN_PRINCIPLES.md` §13.*

**In newtron.**

- **Preconditions** are `PreconditionChecker` calls at the start of each
  operation (`precondition.go`), for example `RequireVLANExists`,
  `RequireACLTableExists`, `RequireVTEPConfigured`. They read the Node's own
  state: the intent records (`RequireACLTableExists`), the projection
  (`RequireVTEPConfigured`), or the node's resolved values.
- **The schema** is `schema.go` in `pkg/newtron/device/sonic`. It is
  fail-closed: an unknown table or field is an error. `render` checks every
  entry against it before the entry enters the projection, in every state of
  the Node; `ChangeSet.Apply` does not check again.
- **YANG is the authority** for value constraints. To add a table or field:
  1. Read the YANG model in `sonic-yang-models/yang-models/`.
  2. Add it to `schema.go` with a `// YANG:` comment naming the source.
  3. Update `yang/constraints.md`.
  4. Add cases to `schema_test.go`.
- **A field must be in three places**, or it is lost when the projection is
  rebuilt and a correctly configured device reads as drifted: `schema.go`,
  the typed struct in `configdb.go`, and the hydrator in
  `configdb_parsers.go`.

Refusals are typed, and the type decides the HTTP status:

| Refusal | Type | Status |
|---|---|---|
| The thing is missing, or in the wrong state for this operation | `util.PreconditionError` | 409 |
| The thing is in use by something else, which the error names | `util.ConflictError` | 409 |
| The request is malformed or a value is invalid | `util.ValidationError` | 400 |
| A read by name finds nothing | `util.NotFoundError`, which unwraps to the same precondition kind as the first row | 404 |

The two 409s are different types on purpose. Replay skips a step that fails
with a precondition error or a missing definition, and aborts on anything
else. An operation refuses before it writes anything. The drift check's
refusal is not one of these four and answers 500 today.

## 14. Verify Your Writes; Observe Everything Else

*Principle: `DESIGN_PRINCIPLES.md` §14.*

**In newtron.**

| Question | Who answers | With |
|---|---|---|
| Did my writes land in CONFIG_DB? | newtron, as an assertion | `ChangeSet.Verify` |
| Did a route appear on this device? | newtron, as data | `GetRoute` (APP_DB), `GetRouteASIC` (ASIC_DB) |
| Is this device healthy? | newtron, as data | `HealthCheck` |
| Did the route reach the neighbour? Does traffic flow? | the orchestrator | newtrun's steps, across devices |

The read methods return what they found, for example a `RouteEntry` or nil.
They do not return a verdict.

## 15. Every Operation Has an Opposite — What You Create, You Can Remove

*Principle: `DESIGN_PRINCIPLES.md` §15.*

**In newtron.** Each operation's opposite is declared once, as `Inverse` in
its `OpSpec` in `op_registry.go`. That registry is the only place an
operation's opposite is named.

| Operation | Opposite |
|---|---|
| `create-vrf` | `delete-vrf` |
| `create-vlan` | `delete-vlan` |
| `create-portchannel` | `delete-portchannel` |
| `add-pc-member` | `remove-portchannel-member` |
| `create-acl` | `delete-acl` |
| `add-acl-rule` | `remove-acl-rule` |
| `bind-macvpn` | `unbind-macvpn` |
| `bind-ipvpn` | `unbind-ipvpn` |
| `configure-irb` | `unconfigure-irb` |
| `add-static-route` | `remove-static-route` |
| `add-bgp-evpn-peer` | `remove-bgp-evpn-peer` |
| `apply-service` | `remove-service` |
| `configure-interface` | `unconfigure-interface` |
| `add-trunk-vlan` (the record `configure-interface` writes for each tagged VLAN) | `remove-trunk-vlan`, which removes that one membership |
| `add-bgp-peer` | `remove-bgp-peer` |
| `set-property` | `clear-property` |
| `bind-acl` | `unbind-acl` |
| `bind-qos` | `unbind-qos` |

Not pairs:

- **`setup-device`**, the baseline. The registry gives its opposite as
  `reconcile`: the device is rebuilt as a whole.
- **`refresh-service`**, which removes and re-applies in one operation.
- **The `update-*` operations** (`update-bgp-peer`, `update-bgp-evpn-peer`,
  `update-static-route`, `update-acl-rule`, `update-irb`), which change a
  row in place (§48).
- **`interface-init` and `deploy-service`**, records written as a side
  effect of other operations and never asked for directly.

How an opposite finds what to remove:

- **From the identity alone.** Removing a BGP neighbour clears all three of
  its address-family rows whether or not it had them
  (`DeleteBGPNeighborConfig`). Unbinding QoS clears `QUEUE|<port>|0` to
  `QUEUE|<port>|7`: `MaxQueuesPerPort` is 8, and every queue write is checked
  against it.
  A delete of a row that was never there is harmless and verifies as absent.
- **From names the forward operation recorded**, where the names cannot be
  worked out: `apply-service` records the content-hashed objects it made
  (`ingress_acl`, `egress_acl`, `route_policy_keys`), and removal deletes
  exactly those, each only once no other service uses it. (Today these
  names are rewritten when a definition changes, §25.)
- **From the records' dependency graph** (§43): `unconfigure-interface`
  returns an interface to unmanaged. It removes every record on the
  interface, leaves of the graph first, each through that record's own
  opposite, and then the interface's identity record. It refuses while a
  service is bound, because `remove-service` owns that teardown. So it is
  wider than the opposite of one `configure-interface`. A record that still
  has children cannot be deleted.

A reverse operation does not read the specifications. Where it needs a value
from a higher level, it reads the copy in its record (§22).

The pairing holds on two more axes (`DESIGN_PRINCIPLES.md` §15, "Symmetry is an
axis, not a direction"), each of which has produced defects:

- **Every write has a matching read.** A field or a scope accepted by a
  write must come back from every read, list and query of the same thing.
- **Every check made when loading is made when writing**, by one validator
  that both call, so a write cannot store what a load would reject.

When adding an operation: write the forward and its opposite in the same
commit (`DESIGN_PRINCIPLES.md` §15).

## 16. Verb Vocabulary — The Name Is the Lifecycle Contract

*Principle: `DESIGN_PRINCIPLES.md` §16.*

**In newtron.** Operation names are the constants `Op…` in
`pkg/newtron/device/sonic/configdb.go`. They are also the last part of the
API route and the `operation` field stored in each intent record on a
device, so renaming one means migrating stored data.

| Verb | Used for | Opposite | Examples |
|---|---|---|---|
| `setup-` | the device baseline | none of its own | `setup-device` |
| `create-` | a named resource with its own lifetime | `delete-` | `create-vlan`, `create-vrf`, `create-acl`, `create-portchannel` |
| `add-` | one more instance in a collection | `remove-` | `add-acl-rule`, `add-bgp-peer`, `add-static-route`, `add-pc-member` |
| `bind-` | a relationship between two things | `unbind-` | `bind-ipvpn`, `bind-macvpn`, `bind-acl`, `bind-qos` |
| `apply-` | a composite | `remove-` | `apply-service` |
| `configure-` | several fields on something that already exists | `unconfigure-` | `configure-interface`, `configure-irb` |
| `set-` | one field | `clear-` | `set-property` |
| `update-` | an in-place change to one row; it adds nothing, so it has no opposite of its own and is undone by another update | — | `update-acl-rule` |

Inside the code the same verbs name the functions that build entries
(`createVlanConfig` / `deleteVlanConfig`, `enableArpSuppressionConfig` /
`disableArpSuppressionConfig`, `bindIpvpnConfig` / `unbindIpvpnConfig`).
Two further distinctions used there: `destroy…` for a teardown that also
removes rows belonging to the resource itself, and `ensure…` for a function
that guarantees a mode or state and creates no record.

## 17. Operation Granularity — Coherent, Not Minimal

*Principle: `DESIGN_PRINCIPLES.md` §17.*

**In newtron.**

- **The baseline is one operation.** `setup-device` writes the device
  metadata, the loopback, the BGP globals and the VTEP together, because
  none of them leaves a useful device on its own.
- **Resources in their own right**, each with one record: a VLAN
  (`vlan|<id>`), a VRF (`vrf|<name>`), an ACL (`acl|<name>`), a PortChannel
  (`portchannel|<name>`), a MAC-VPN binding (`macvpn|<vlan>`), the device
  (`device`).
- **Members of a container**, each with its own record that depends on the
  container's: a rule of a standalone ACL (`acl|<table>|<rule>`), a member
  of a PortChannel (`portchannel|<name>|<member>`).
- **Members of a forwarding domain**, recorded on the interface: a VLAN
  membership (`interface|<port>|vlan|<id>`).
- **The content of a content-hashed object** has no records. A service's
  filter ACL has one record, `acl|<name>`, carrying the name of the filter
  definition in its `filter` field; its rules are not recorded.

**State today.** The `filter` field is not read by any operation to keep the
standalone ACL operations away from a content-hashed ACL (§9).

## 18. Write Ordering and Daemon Settling

*Principle: `DESIGN_PRINCIPLES.md` §18.*

**In newtron.**

- **Within an operation**, the functions that build entries return them
  parents first, and the opposite deletes children first. Nothing sorts them
  afterwards.
- **In a reconcile**, tables are ordered by `tablePriority`
  (`configdb_diff.go`): deletes run children first, writes run parents
  first.

  | Tier | Tables |
  |---|---|
  | 0 | `VRF`, `VLAN`, `PORTCHANNEL`, `LOOPBACK_INTERFACE`, `VXLAN_TUNNEL`, `ACL_TABLE`, `SCHEDULER`, `DSCP_TO_TC_MAP`, `TC_TO_QUEUE_MAP`, `WRED_PROFILE`, `PREFIX_SET`, `COMMUNITY_SET`, `STATIC_ROUTE`, `SAG_GLOBAL`, `SUPPRESS_VLAN_NEIGH` |
  | 1 | `VLAN_MEMBER`, `VLAN_INTERFACE`, `INTERFACE`, `PORTCHANNEL_INTERFACE`, `PORTCHANNEL_MEMBER`, `BGP_GLOBALS`, `VXLAN_EVPN_NVO`, `ACL_RULE`, `PORT_QOS_MAP`, `QUEUE`, `BGP_PEER_GROUP`, `ROUTE_MAP` |
  | 2 | `BGP_NEIGHBOR`, `BGP_GLOBALS_AF`, `BGP_GLOBALS_EVPN_RT`, `ROUTE_REDISTRIBUTE`, `BGP_PEER_GROUP_AF`, `VXLAN_TUNNEL_MAP`, `BGP_EVPN_VNI` |
  | 3 | `BGP_NEIGHBOR_AF` |

- **There is no `time.Sleep` between writes.** Where one of SONiC's programs
  depends on another having finished, the wait is on a fact that can be
  checked. The polling helper, `pollUntil`, is in newtrun; suites use it to
  wait for convergence.
- **The recorded race** (RCA-037): `intfmgrd` binds an interface to a VRF
  before `vrfmgrd` has created the VRF's kernel device, and does not retry.
  Ordering within one delivery does not prevent it. The recorded case sets
  the binding again with a step in its test suite.

**State today.** `STATIC_ROUTE` and `SUPPRESS_VLAN_NEIGH` are in tier 0
although each names a VRF or a VLAN, so the tiers do not put them after
what they depend on. Do not copy this.

When adding a table: place its entries after what it depends on, place its
deletion before, add it to `tablePriority`, and record any race a test
reveals as an RCA in `docs/rca/`.

---

# Part V: What the Node Records

## 19. Unified Intent Model

*Principle: `DESIGN_PRINCIPLES.md` §19.*

**In newtron.** A record is one row of `NEWTRON_INTENT`, keyed by the
resource it belongs to (§44). The type is `sonic.Intent`.

| Field | Holds |
|---|---|
| resource | the row's key, for example `interface\|Ethernet0\|service` or `vlan\|100` |
| operation | the operation that wrote it, for example `apply-service` |
| name | the definition it was made from, if any, for example the service's name |
| parents, children | the records it depends on and the records that depend on it (§43) |
| state | always `actuated` for a record on a device |
| params | the operation's values, as a flat map of strings |

- There is no field for the kind of record. The operation name says what
  the params mean.
- `writeIntent` is how an operation writes a record. It puts the record at the front of the
  operation's `ChangeSet`, so the record is written before the rows it
  explains. `deleteIntent` puts the deletion at the end, and refuses while
  the record has children.
- A record written through `writeIntent` replaces the previous record for
  the same resource. There is one record per resource, not one per
  operation run.
- Where two operations write the same kind of record, one function owns its
  contents and both call it: `createACLIntent` / `deleteACLIntent` for
  `acl|<name>`, `createQoSBindingIntent` / `deleteQoSBindingIntent` for
  `interface|<port>|qos`.

## 20. On-Device Intent, with the Specs, Reconstructs Expected State

*Principle: `DESIGN_PRINCIPLES.md` §20.*

**In newtron.**

- **The manifest.** Each operation's `OpSpec` in `op_registry.go` lists its
  params and marks each as supplied by the caller (`caller`) or worked out by
  the operation (`recorded`); both kinds are stored in the record, and gives its `Replay` and `Export` functions. There
  is no switch statement over operations to keep in step.
- **Export and replay.** `IntentsToSteps` turns the records into steps of
  the form a topology file holds. `ReplayStep` runs one step through its
  operation.
- **The check.** `TestOpRoundTrip` (node package) runs every registered
  operation with every caller param set, exports the records, replays them
  onto a fresh Node, and requires the records and the projection to be
  exactly equal. An operation missing from the test fails a coverage guard;
  a param that does not survive fails as a difference in one field.
- **A record whose definition is gone.** `replaySteps` skips a step that
  fails with `spec.NotFoundError` (its definition no longer exists) or with
  `util.ErrPreconditionFailed` (it no longer applies to this device). Any
  other error aborts the rebuild. Both must be wrapped with `%w` so the type
  survives.
- **Seeing records as they are stored.** `GET …/intent/snapshot` returns the
  records as stored on the device; `newtron <device> intent snapshot` and
  `intent snapshot-diff` use it. The intent-tree route returns records as
  recomputed.

When adding an operation: write the method with `writeIntent`, add its
`OpSpec`, and add it to the round-trip sequence.

**State today.**

- Leaving a deployed content-hashed object as it was deployed, after its
  definition is edited, is not implemented. Its name is worked out again
  from the current definition on every projection rebuild
  (`DESIGN_PRINCIPLES.md` §20, §25).
- A skipped record is left out of the rebuilt set, so its rows show as extra
  on the device and its own opposite cannot be called: the operation refuses
  because it finds no record.

## 21. Expected State Is Derived — No Journal on the Device

*Principle: `DESIGN_PRINCIPLES.md` §21.*

**In newtron.**

- **Reading drift.** `Node.Drift` returns the differences as data: rows
  missing, rows extra, rows modified.
- **Repairing a device that differs from its own records.**
  `Node.Reconcile`, in one of two modes:

  | Mode | What it does | Default when |
  |---|---|---|
  | delta | delivers the records (`ReplaceAll` on `NEWTRON_INTENT`), computes the differences, and writes only those rows (`ApplyDrift`), in one Redis transaction | the Node works from the device's records |
  | full | reloads the device's configuration (`ConfigReload`), then replaces everything newtron owns (`ReplaceAll`) | the Node works from `topology.json`: a build or rebuild |

  A delta reconcile deletes and rewrites each differing row. It is not
  promised to be without disruption.
- Both modes skip the drift check, save the configuration afterwards
  (`SaveConfig`), and use the same `Reconcile` method. There is no second
  path that writes corrections.
- **A deployed definition that was edited** leaves the operator a decision
  (`DESIGN_PRINCIPLES.md` §21): run `Reconcile`, which applies the change
  and can disrupt, or restore the original definition, after which the
  comparison is clean again and nothing is written. newtron refuses other
  writes to the device until one of the two is done. The content of a
  content-hashed object is meant to be the exception (§25).

**State today.** The drift comparison does not tell the three causes apart:
the device was edited, a deployed definition was edited, or newtron's own
code now produces different rows. `docs/newtron/spec-diff-design.md`
describes designs for telling them apart; none is built.

The third cause is the consequence of bad testing and should never happen
in production. If it does, the drift check should prevent it from doing
damage. It refuses every ordinary write on the affected devices. It does
not stop a reconcile, which skips the check and delivers the new rows, and
the refusal's own text says "reconcile first".

**A device with no intent records.** `Lock` runs the drift check only when
the Node holds at least one intent record. A device with none is rebuilt
from `topology.json`, whatever the reason it has none: a new switch, or a
deleted `NEWTRON_INTENT` table. If rows remain after the rebuild that
`topology.json` does not carry, a reconcile removes them. Until
`setup-device` has written the device record, `writeIntent` refuses every
other operation, because each record's parents lead to that record.

## 22. What a Record Holds — Its Own Values, and References Upward

*Principle: `DESIGN_PRINCIPLES.md` §22.*

**In newtron.** A record's params are of two kinds, marked in the
operation's `OpSpec`:

- **Caller params** are the operator's values: a service name, an address,
  a peer AS, a VLAN ID. `IntentsToSteps` exports these.
- **Recorded params** are values the operation worked out, many of them
  copies of values that belong to a higher level. They are not exported;
  replay works them out again.

The reverse operations that read copies of higher-level values today:

| Reverse operation | Copies it reads from its record |
|---|---|
| `unbind-macvpn` | `vni`, `arp_suppression` |
| `unbind-ipvpn` | `l3vni`, `l3vni_vlan`, `route_targets` |
| `remove-service` | `l2vni`, `l3vni`, `vlan_id`, `arp_suppression`, `service_type`, `vrf_type`, `qos_policy`, `peer_group`, `redistribute_vrf` |
| the teardown of the IRB a service made (`destroyIRB`) | `ip_address`, `anycast_mac` |
| `clear-property` | `default_speed` |

`remove-service` also reads the names of the content-hashed objects it made
(`ingress_acl`, `egress_acl`, `route_policy_keys`). Those are not copies: the
record is meant to be the authority for which objects a service was deployed
with (§25).

No reverse operation reads the specifications.

**State today.** The copies are rewritten from the current definitions
whenever the projection is rebuilt, which is before every operation. After a
definition is edited, the copy holds the new value, so the reverse would
aim at the wrong rows (on a running device the drift check refuses the
operation first); after a definition is deleted, the record is skipped and the
reverse refuses. So the copies do not yet work as the safeguard they are
meant to be.

## 23. Bounded Device Footprint

*Principle: `DESIGN_PRINCIPLES.md` §23.*

**In newtron.**

- `NEWTRON_INTENT` holds one row per resource. Repeating an operation
  rewrites its row; it does not add one.
- Nothing about past operations is written to the device. The record of
  what was done is the audit log on the server
  (`networks/<network>/audit/audit.log`), written when auditing is on.
- The device lock is one key in STATE_DB with an expiry.

**State today.** A table named `NEWTRON_HISTORY` is declared in the schema
and excluded from drift, and nothing writes it. It is left over from a
design that was removed; do not build on it.

---

# Part VI: Shared Objects and Policy

## 24. Policy vs Infrastructure — Shared Objects Have Independent Lifecycles

*Principle: `DESIGN_PRINCIPLES.md` §24.*

**In newtron.** What `apply-service` creates falls into two sets.

| | Tables | Lifetime |
|---|---|---|
| Shared, one for many interfaces | `ACL_TABLE`, `ACL_RULE`, `ROUTE_MAP`, `PREFIX_SET`, `COMMUNITY_SET`, `VRF`, `VLAN`, `VXLAN_TUNNEL_MAP`, `BGP_PEER_GROUP`, `BGP_PEER_GROUP_AF`, `DSCP_TO_TC_MAP`, `TC_TO_QUEUE_MAP`, `SCHEDULER`, `WRED_PROFILE` | created with the first user, removed with the last |
| Belonging to one interface | its `INTERFACE` or `PORTCHANNEL_INTERFACE` rows, its `BGP_NEIGHBOR` and `BGP_NEIGHBOR_AF`, its `VLAN_MEMBER`, its `PORT_QOS_MAP` and `QUEUE` rows | created and removed with that interface's service |

- **Who still uses a shared object** is worked out from the intent records
  each time; no count is stored. `aclPortsFromIntents` gives an ACL's ports
  from the service bindings; `isQoSPolicyReferenced` and `childlessExcept`
  answer whether anything still needs an object.
- **The bridge domain a service assembles.** The VLAN and its L2 VNI are
  shared and go with the last user. A port's membership of the VLAN belongs
  to the service that put it there and goes with that service. An IRB
  service does not add members: ports join its VLAN by `configure-interface`
  or `add-trunk-vlan`.
- **Something attached by a primitive to a thing a service created.**
  Removing the last service is refused while such a dependent remains, and
  the refusal names it (main document §15). The cases:

  | The service creates | Attached by primitive | Removing the last service |
  |---|---|---|
  | the VLAN (IRB service) | member ports | refused |
  | the VLAN (bridged service) | other member ports, a gateway by `configure-irb` | refused |
  | the VRF | a static route, an interface routed into it by `configure-interface` | refused |
  | the interface's address (routed service) | a BGP peer on that interface | refused |
  | the gateway on the VLAN interface (IRB service) | a BGP peer or other record on it | refused |

  **State today.** The VRF and address rows refuse, through the general rule
  that a record with dependents cannot be deleted (`deleteIntent` returns a
  `ConflictError` naming them). The three other rows do not: the service is
  removed and the VLAN, its L2 VNI or the gateway is left standing. An IRB
  service leaves its VLAN and L2 VNI standing even when nothing uses them.
  `delete-portchannel` removes its members itself; that is a primitive
  deleting its own container, outside this rule.
- **A VLAN or membership an operator made, which a service then also uses,**
  is removed with the last service that uses it. Whatever falls into the
  context of a service is acted on by that service's cleanup, whether or not
  it existed before (main document §15); there is no marker for who made an
  object. Removing a primitive by its own operation is different:
  `unconfigure-interface` removes the membership and leaves the VLAN.
- **The shared default scheduler**, `SCHEDULER|DEFAULT`, is used by every
  bound port's idle queues whichever policy the port carries, so it is
  removed only when the last QoS binding on the device goes
  (`reapDefaultScheduler`).

How each shared object is changed today:

| Object | Its name | Changed by |
|---|---|---|
| a service's filter ACL, a route map, a prefix set, a community set | carries a content hash (§25) | a new object under a new name |
| a QoS policy's maps and schedulers | the policy's name | not edited while deployed; the service is removed first, or a new policy is defined and ports moved to it |
| a VRF, a VLAN, a peer group | named for what it is | field changes on the same row |

## 25. Content-Hashed Naming — Version Shared Objects by What They Write

*Principle: `DESIGN_PRINCIPLES.md` §25.*

**In newtron.**

- **Where it is used.** A service's filter becomes an `ACL_TABLE` and its
  `ACL_RULE` rows; a service's route policy becomes `ROUTE_MAP`,
  `PREFIX_SET` and `COMMUNITY_SET` rows. The strategic choice covers
  filters; route policy uses the same naming, and how a route-policy change
  should be rolled out is still being worked out.
- **The name** ends in eight uppercase hex characters: the first four bytes
  of a SHA-256 over the fields that will be written (`util.ContentHash`).
  For a filter it is computed from the fields built from its rules as the
  definition gives them (`computeFilterHash`); see the fifth item under
  "State today". The
  ACL's `ports` field is not part of the hash, so interfaces joining and
  leaving do not change the name.
- **Objects that refer to each other** are hashed bottom up: a prefix set's
  name is settled first, then the route map that refers to it, so a change
  in a prefix set gives the route map a new name too. The chain stops at the
  peer group, which is named for the service and is updated in a field.
- **Removal reads recorded names.** The names generated for a service are
  kept in its record (`ingress_acl`, `egress_acl`, `route_policy_keys`), and
  removal deletes exactly those, each once no other service uses it. Nothing searches CONFIG_DB for them.
- **Refresh** compares the route-policy names recorded before and after
  (`diffRoutePolicyKeyCSV`) and deletes the ones no longer used.

**State today.** Five things do not yet match the principle.

1. **Deployed objects do not stay as deployed.** The name is worked out
   again from the current definition on every projection rebuild, so an edit to a
   filter moves the expected name for every service that uses it at once,
   and each such device reads as drifted until it is reconciled.
2. **The replacement is not built first.** `refresh-service` removes and
   then re-applies. A reconcile (`ApplyDrift`) runs all its deletes before
   its writes, so a filter change removes the old `ACL_TABLE`, and its port
   bindings, before the new one exists. For that moment those ports carry no
   filter. The transaction does not prevent this: each command still raises
   its own notification to SONiC's programs.
3. **The hash check is not implemented.** Damage to a deployed object is
   found by comparing its rows with the expected ones.
4. **A superseded object can be left behind after a refresh**, because the
   recorded names are rewritten along with the definition, and the
   before-and-after comparison then finds no difference.

5. **A filter's hash does not cover the contents of a prefix list its rules
   refer to**, only the prefix list's name. A change inside the prefix list
   changes what is written and leaves the ACL's name as it was.

## 26. BGP Peer Groups — The Protocol's Native Sharing Mechanism

*Principle: `DESIGN_PRINCIPLES.md` §26.*

**In newtron.**

```
BGP_PEER_GROUP|TRANSIT                  → { admin_status: up }
BGP_PEER_GROUP_AF|TRANSIT|ipv4_unicast  → { route_map_in: ..., route_map_out: ... }
BGP_NEIGHBOR|default|10.1.0.1           → { peer_group_name: TRANSIT, asn: 65002 }
```

- A service with BGP routing has one `BGP_PEER_GROUP` named after the
  service. It is created with the first interface that applies the service
  and removed with the last.
- Each of the service's neighbours refers to it through `peer_group_name`.
  The route maps are fields on `BGP_PEER_GROUP_AF`.
- Underlay peers, declared in the topology, do not use a peer group.
- Overlay (EVPN) peers that a node's own specification declares are owned
  by that specification; `add-bgp-evpn-peer` refuses to adopt one.

**State today.** A change of route policy changes the route-map fields on
the peer group in place, so it reaches every neighbour of that service
together. There is no way yet to move some neighbours and not others.

---

# Part VII: Code Architecture

## 27. Single Owner Per Data Object

*Principle: `DESIGN_PRINCIPLES.md` §27.*

**In newtron.** Each CONFIG_DB table is written by one feature, which is a
pair of files in `pkg/newtron/network/node`: `<feature>_ops.go` holds the
operations and `<feature>_config.go` holds the functions that build the
entries.

| Feature (files) | Tables |
|---|---|
| vlan | `VLAN`, `VLAN_MEMBER`, `VLAN_INTERFACE`, `SAG_GLOBAL` |
| vrf | `VRF`, `STATIC_ROUTE`, `BGP_GLOBALS_EVPN_RT` |
| bgp | `BGP_GLOBALS`, `BGP_GLOBALS_AF`, `BGP_NEIGHBOR`, `BGP_NEIGHBOR_AF`, `BGP_PEER_GROUP`, `BGP_PEER_GROUP_AF`, `ROUTE_REDISTRIBUTE`, `DEVICE_METADATA` |
| evpn | `VXLAN_TUNNEL`, `VXLAN_EVPN_NVO`, `VXLAN_TUNNEL_MAP`, `SUPPRESS_VLAN_NEIGH`, `BGP_EVPN_VNI` |
| acl | `ACL_TABLE`, `ACL_RULE` |
| qos | `PORT_QOS_MAP`, `QUEUE`, `DSCP_TO_TC_MAP`, `TC_TO_QUEUE_MAP`, `SCHEDULER`, `WRED_PROFILE` |
| interface | `INTERFACE`, `PORTCHANNEL_INTERFACE`, and the fields it sets on `PORT` rows (the rows themselves are the platform's) |
| baseline | `LOOPBACK_INTERFACE` |
| portchannel | `PORTCHANNEL`, `PORTCHANNEL_MEMBER` |
| service | `ROUTE_MAP`, `PREFIX_SET`, `COMMUNITY_SET` |
| intent (`intent_ops.go`) | `NEWTRON_INTENT` |

Other data, and who owns it, is in §8.

**The six QoS tables have a second claimant.** SONiC's `config qos reload`
deletes those six tables and writes them again from the platform's template,
so it and newtron destroy each other's rows there. Its rows read as drift,
and a reconcile removes them. The same command also clears `CABLE_LENGTH`
and the `BUFFER_*` tables, which newtron does not write or check, so that
loss is not visible to newtron at all. **Never give a device that newtron
manages its QoS through `config qos reload`.**

When adding state of any kind, find who already owns it. Do not add a second
writer; call the owner.

## 28. File-Level Feature Cohesion

*Principle: `DESIGN_PRINCIPLES.md` §28.*

**In newtron.**

- A feature's operations, reads, types and checks are in its
  `<feature>_ops.go`; its entry builders are in `<feature>_config.go`. For
  example `CreateVLAN`, `GetVLAN` and `VLANInfo` are all in the vlan files.
- `service_ops.go` holds `ApplyService`, `RemoveService` and
  `RefreshService`. They call the owning feature's builders for every row
  and build none of their own, apart from the three tables the service
  feature owns.
- `pkg/newtron/network/topology.go` runs a build from the topology's steps.
  It calls operations and names no CONFIG_DB table or key.
- `op_registry.go` holds what is known about each operation as a whole: its
  scope, its opposite, its params, how it is replayed and exported.

## 29. Pure Config Functions — Separate Generation from Orchestration

*Principle: `DESIGN_PRINCIPLES.md` §29.*

**In newtron.** Every entry builder is a plain function in a
`<feature>_config.go` file. It takes names and values and returns
`[]sonic.Entry`. It does not read the Node. What a teardown needs from the
records is read by the operation that calls it and passed in as arguments:

```go
func createVlanConfig(vlanID int, opts VLANConfig) []sonic.Entry
func deleteVlanConfig(vlanID int) []sonic.Entry
func destroyVrfConfig(vrfName string, l3vni, l3vniVlan int, routeTargets []string) []sonic.Entry
```

A simple operation passes its builder to `Node.op` (§3). The same builder is
used whether the Node is offline, connected or actuated.

## 30. Respect Abstraction Boundaries

*Principle: `DESIGN_PRINCIPLES.md` §30.*

**In newtron.**

- An operation scoped to an interface is a method on `Interface`; an
  operation scoped to the device is a method on `Node`. The scope is
  declared in the operation's `OpSpec` (`ScopeInterface` or `ScopeNode`).
- Where the subject is a container, the operation is on the container:
  adding a member to a PortChannel and adding a rule to a standalone ACL are
  `Node` operations that name the container.
- The public package's wrappers delegate. The public `Interface.BindQoS`
  checks authorization, normalizes the policy name and calls the internal
  `Interface.BindQoS`; it does not implement the operation again.

## 31. Node as Device Isolation Boundary

*Principle: `DESIGN_PRINCIPLES.md` §31.*

**In newtron.**

- Each `Node` holds its own projection, its own connection when it has one,
  and its own interfaces. An `Interface` holds only a pointer to its `Node`
  and its name, and reads everything else on demand.
- In the server each device has one `NodeActor`, which runs one piece of
  work at a time (`NodeActor.do`). `NodeActor.execute` rebuilds the Node and
  then runs the work.
- **The device lock** is a key in the device's own STATE_DB, taken by a
  script that refuses if the key exists, whoever holds it. It expires after
  one hour (`defaultLockTTL`) so that a crashed holder cannot block the
  device for ever. STATE_DB is cleared when the device reboots. The lock
  keeps two newtron writers apart; it cannot stop another program writing to
  CONFIG_DB.

## 32. Verb-First, Domain-Intent Naming

*Principle: `DESIGN_PRINCIPLES.md` §32.*

**In newtron.**

- A function that acts starts with a verb. Operations use the verbs of §16.
  Internal helpers add `destroy`, `enable`, `disable`, `assign`, `unassign`,
  `generate` and `ensure`.
- CONFIG_DB words such as "entry" and "sub-entry" belong in comments, not in
  names. The one suffix in use is `Config` on an entry builder
  (`createVlanConfig`).
- `create…` writes a record or a row and has a nameable reverse:
  `createVLANMembership` / `destroyVLANMembership`,
  `createRoutedAssociation` / `destroyRoutedAssociation`.
- `ensure…` guarantees a mode or state and writes no record:
  `EnsureUnifiedConfigMode`.
- Names without a verb are for types, constructors (`NewServer`), functions
  that return a key (`aclKey`, `bindingKey`), predicates (`is…`, `has…`) and
  plain accessors.

## 33. Public API Boundary — Types Express Intent, Not Implementation

*Principle: `DESIGN_PRINCIPLES.md` §33.*

**In newtron.**

- The public package is `pkg/newtron`. The internal packages are
  `pkg/newtron/network`, `pkg/newtron/network/node` and
  `pkg/newtron/device/sonic`.
- Public types are in `pkg/newtron/types.go`. Operations take the names of
  definitions as strings, and values an operator gives directly; the package
  resolves the definitions.
- A type that crosses the boundary is converted by a function, even when
  its fields happen to match today.
- To add to the API: define the public type in `types.go`, add the method
  to the public `Node`, `Interface` or `Network`, and convert the internal
  type at the boundary.

**State today.** These files import internal packages:
`cmd/newt-server/main.go`; in newtrun `progress.go`, `state.go`,
`api/reporter.go`, `api/types.go`; in the server `audit_capture.go`,
`server.go`, `handler_network.go`, `actors.go`; and
`pkg/newtron/client/node.go`.

## 34. Transparent Transport — The Middle Layer Has No Logic

*Principle: `DESIGN_PRINCIPLES.md` §34.*

**In newtron.** The HTTP server is `pkg/newtron/api`. A handler decodes the
request, makes a closure that calls the public API, hands it to the device's
`NodeActor`, and encodes the result. A new route is one handler and one line
registering it in `handler.go`. The SSH connection to a device is kept for an
idle period (five minutes by default) and reused; the device's state is not
kept between requests.

## 35. Import Direction, Interface State, and Projection Rebuild

*Principle: `DESIGN_PRINCIPLES.md` §34.*

**In newtron.**

- **Import direction.** `pkg/newtron/network` imports
  `pkg/newtron/network/node`, and never the reverse. A Node reaches its
  network's definitions through the `SpecProvider` interface, which the
  network implements.
- **No kept interface state.** `Interface` has two fields, its Node and its
  name.
- **Rebuild before every unit of work.** `NodeActor.rebuildNode` resolves
  the node's view of the definitions and rebuilds the projection before each
  piece of work. Rebuild time grows a little faster than the number of
  records; `TestRebuildProjectionBudget` holds it within a budget.

---

# Part VIII: Working Conventions

## 36. Normalize at the Boundary

*Principle: `DESIGN_PRINCIPLES.md` §35.*

**In newtron.** `util.NormalizeName` turns a name into its canonical form:
uppercase, hyphens to underscores, `[A-Z0-9_]` only. It is applied in two
places: by the spec loader to every name and every reference to a name when
definitions are loaded, and by the public API to a name given in a request.
After that every map key, every reference and every CONFIG_DB key built
from a name is canonical. Operations in the node package do not normalize.

Where newtron forms a name from a definition's name, the result is all
uppercase (`TRANSIT`, `PROTECT_RE`), and a number is joined to its word
(`VNI1001`). Key forms that SONiC fixes are kept as SONiC has them: a VLAN
is `Vlan100`, and a VRF's name must begin `Vrf`, so it is `Vrf_<SERVICE>`
(§9).

## 37. Platform Patching — Fix Bugs, Don't Reinvent Features

*Principle: `DESIGN_PRINCIPLES.md` §36.*

**In newtron.** The test for a patch to SONiC: does it use the same
CONFIG_DB signals and perform the same intended action as the community's
design?

- **A valid patch:** `newtron-vni-poll`, installed on CiscoVS by newtlab's
  boot patches. It reads the standard `VRF` table and does what the
  community's program was meant to do, by polling where notification is
  broken.
- **Not valid:** a table of newtron's own, such as a `NEWTRON_VNI`, that
  SONiC's programs never read.

Known platform faults and their workarounds are recorded in `docs/rca/`.
Read it before working on a SONiC-specific problem.

## 38. Observe Behavior, Don't Trust Schemas

*Principle: `DESIGN_PRINCIPLES.md` §37.*

**In newtron.** Before writing CONFIG_DB entries for a SONiC feature:

1. Find the SONiC CLI command for it and read its source for the tables,
   fields and order.
2. Configure it through that CLI on a real device and capture the resulting
   CONFIG_DB.
3. Read the source of the program that consumes those entries.
4. Write the same entries in the same order.
5. Test it in a focused newtrun suite before using it in a composite.

A belief about how one of SONiC's programs behaves is acted on only when it
has been observed on a device and recorded in `docs/rca/`.

## 39. One Mechanism Per Capability

*Principle: `DESIGN_PRINCIPLES.md` §34.*

**In newtron.** Each of these exists once, and everything that needs it
calls it:

| Mechanism | Where |
|---|---|
| the SSH tunnel and Redis client | `pkg/newtron/device/sonic` |
| the schema | `pkg/newtron/device/sonic/schema.go` |
| the difference between expected and actual (`DriftEntry`, `DiffConfigDB`) | `pkg/newtron/device/sonic/configdb_diff.go` |
| the HTTP client for newtron | `pkg/newtron/client` |
| what is known about each operation | `op_registry.go` |
| a record's contents, where two operations write it | one owning function (§19) |

Before writing something that looks like one of these, find the existing
one. Where two paths would give one thing two answers, write one function
that both call.

## 40. Greenfield — Backwards Compatibility Is a Non-Goal

*Principle: `DESIGN_PRINCIPLES.md` §38.*

**In newtron.**

- A change to a format, a field or a route is made everywhere in one commit.
  There are no shims, no deprecated aliases and no detection of older
  formats. What is no longer wanted is deleted.
- **Supporting several SONiC releases and platforms is not compatibility
  with newtron's past.** It is handled as data (§41). Today one SONiC release is
  in use, so nothing yet holds a difference between releases.
- **The HTTP API.** Routes begin `/newtron/v1/`, `/newtlab/v1/` and
  `/newtrun/v1/`. The version segment is a provision for the future. There
  is one version of each today, and newtron and newtcon change together.
- **One thing is costly to rename:** the operation names and param names
  stored in intent records on devices. Renaming one is a migration of stored
  data.

## 41. Multi-Version Readiness — Version Differences as Data, Not Code

*Principle: `DESIGN_PRINCIPLES.md` §39.*

**In newtron.** What differs between platforms is held as data in
the platform definitions (`PlatformSpec`): the hardware SKU, the ports, and
the features a platform does not support (`SupportsFeature`). Operations
consult that data; they do not branch on a platform's name.
The three seams to keep whole: all Redis access goes through the device
layer (§4), every operation goes through the Node (§31), and every entry is
built by a plain function (§29).

## 42. Testing Discipline

*Principle: `DESIGN_PRINCIPLES.md` §40.*

**In newtron.**

- **Test against real SONiC.** newtlab runs SONiC virtual machines; newtrun
  drives newtron's API against them and checks the result across devices.
  Only configurations newtron considers valid are tested.
- **Start from a freshly deployed lab.** `newtrun start` reuses a lab that
  is already running, so for a cold run destroy the lab first
  (`newtlab destroy <lab>`).
- **A check that finds nothing must fail.** Zero results means SONiC's
  programs have not caught up, not that everything passed.
- **Wait on a fact.** Suites use `pollUntil` with a time limit. A poll
  returns as soon as the fact holds.
- **Watch a new test fail** against the code without the fix before trusting
  it.
- **Unit level.** `TestOpRoundTrip` (§20) and the tests in `pkg/conformance`
  (§49) run without a device.

## 43. Intent DAG — Structural Dependencies Replace Scanning

*No counterpart in `DESIGN_PRINCIPLES.md`: this is a mechanism of newtron's
implementation. It carries out §15, §17 and §19 there.*

**In newtron.** Every record lists the records it depends on (its parents)
and the records that depend on it (its children). On the device these are
the fields `_parents` and `_children`.

- **A child names its parents when it is written.** `writeIntent` takes the
  list of parents and adds the new record to each parent's list of children.
  `deleteIntent` takes it out again. That list is the only part of a
  parent's record that changes; a parent is never told to update a child.
- **`writeIntent` refuses when a named parent has no record.** So nothing
  can be created before what it depends on.
- **`deleteIntent` refuses when the record has children.** So nothing can be
  removed while something depends on it. There is no cascading delete inside
  `deleteIntent`: the operation that removes a parent first removes each
  child through that child's own opposite, or refuses.
- **Rebuilding orders by the graph**, parents before children. A record
  written as a side effect is not itself replayed, and ordering passes
  through it to its parents.
- **`Reconcile` does not use these checks.** It replaces the records as a
  set.

Examples of parents:

| Record | Its parents |
|---|---|
| `vlan\|100`, `vrf\|<name>`, `acl\|<name>` | `device` |
| `interface\|Ethernet0` | `device` |
| `interface\|Ethernet0\|qos`, `interface\|Ethernet0\|service` | `interface\|Ethernet0` |
| `acl\|EDGE_IN\|RULE_10` | `acl\|EDGE_IN` |

## 44. Kind-Prefixed Intent Keys

*No counterpart in `DESIGN_PRINCIPLES.md`: this is a mechanism of newtron's
implementation.*

**In newtron.** `NEWTRON_INTENT` is one table for every kind of record, so
the key carries the kind. Every key is `kind|identity`, and the kind is the
part before the first `|`. The one key with no identity is `device`:

```
device                        the device baseline (one per device)
vlan|100                      a VLAN
vrf|Vrf_CUST                  a VRF
acl|EDGE_IN                   an ACL
acl|EDGE_IN|RULE_10           a rule of a standalone ACL
portchannel|PortChannel1      a PortChannel
macvpn|100                    a MAC-VPN bound to VLAN 100
interface|Ethernet0           an interface's identity
interface|Ethernet0|service   the service bound to it
interface|Ethernet0|vlan|100  its membership of VLAN 100
interface|Ethernet0|routed    its routed configuration
interface|Ethernet0|qos       its QoS binding
```

Code that reads keys splits on the first `|`. Nothing guesses a kind from
what a name looks like. A key is built by its own function (`aclKey`,
`aclRuleKey`, `bindingKey`, `qosBindingKey`, `routedKey`,
`vlanMembershipKey`), not by joining strings where it is used.

## 45. Multi-Parent Rendering in Tree Display

*No counterpart in `DESIGN_PRINCIPLES.md`: this is a mechanism of newtron's
implementation.*

**In newtron.** A record can have more than one parent. An ACL binding on
an interface depends on both the interface and the ACL. The intended rule
for showing records as a tree: a record with several parents is shown in
full under one of them and as a leaf, without its children, under the
others. The public type has a field for this (`IntentTreeNode.Leaf`).

**State today.** Nothing sets that field. The route
`GET …/intent/tree` returns the records as a flat list of steps, while the
CLI command `newtron <device> intent tree` expects a tree of nodes; the two
do not agree.

## 46. HTTP API Boundary — Wire Shape Mirrors Canonical Types

*Principle: `DESIGN_PRINCIPLES.md` §41.*

**In newtron.**

- A response carries the typed thing newtron itself works with: the
  `ChangeSet`'s changes, the projection, `[]DriftEntry`, the intent records,
  a `RouteEntry`. A summary, such as the text preview on a `WriteResult` or
  a count, is given alongside it and never in its place.
- **Drift is returned as `[]DriftEntry`**, the public type, converted from
  the comparison's own. **State today:** a preview carries the `ChangeSet`'s changes
  (`ConfigChange`), a second type for a difference;
  `DESIGN_PRINCIPLES.md` §41 asks for one.
- **One definition of each body.** A request or response body is one public
  type. Handlers do not declare a second struct of the same shape, and
  conversions between an internal type and its public twin are checked by
  the compiler. `pkg/conformance` enforces this
  (`TestNoWireShadowStructs`, `TestHandlersUseConfigConverters`,
  `TestIdenticalPairsUseDirectConversion`).
- **Every field a write accepts comes back from the read** of the same
  thing.
- **newtcon forwards requests to newtron without interpreting them.** A change to a body is agreed with newtcon, and both move together
  (`DESIGN_PRINCIPLES.md` §38).

## 47. CONFIG_DB Composite Key Is the Identity

*Principle: `DESIGN_PRINCIPLES.md` §42.*

**In newtron.** The key pattern of each table is declared in `schema.go`
(`KeyPattern`). An `update-` operation takes the full key to identify the
row and changes fields only. A change to any part of a key, such as a
neighbour's address, a route's prefix or a rule's name, is a `remove-`
followed by an `add-`.

## 48. In-Place Update Is Delivered In Place

*Principle: `DESIGN_PRINCIPLES.md` §43.*

**In newtron.** SONiC's programs read a CONFIG_DB key again on every
notification, and tear down what they built when they find the key absent.
So whether a key is ever absent decides whether state is torn down.

| What is meant | How the operation writes it | What reaches Redis |
|---|---|---|
| an edit in place (`update-…`) | `cs.Replace` | `HSET` of changed and added fields, `HDEL` of removed fields; the key is never deleted |
| a removal and re-creation (`refresh-service`) | `cs.Deletes` then `cs.Adds` | `DEL`, then `HSET` |

- The calling operation chooses. Nothing in the apply layer may turn one
  into the other. In particular, do not batch a `DEL` and an `HSET` of the
  same key so that the key never appears absent: that would make a refresh
  silent, and SONiC's programs would keep state they should have dropped.
  (A delta reconcile is a different path: `ApplyDrift` rewrites a differing
  row with `DEL` and `HSET` inside one transaction. That is how reconcile
  repairs a row, and it is not to be copied into `ChangeSet.Apply`.)
- **The projection follows the wire.** `render` merges a modify into the row
  the projection already holds, because the device's `HSET` does the same.
  A typed hydrator builds its struct only from the fields it is given, so
  without the merge a partial modify would drop the other fields and a
  correct device would read as drifted. `cs.Replace` clears the projection's
  row first, because the row must become exactly the new fields.
- **Verification looks at the final state of each key.** A key deleted and
  then added again is checked as "exists with the new fields".

What an edit in place avoids was measured in RCA-048: with a delete and
re-add, a BGP session could flap though only a field had changed.

## 49. An Invariant Declares Its Enforcement

*Principle: `DESIGN_PRINCIPLES.md` §44.*

**In newtron.** The **Enforcement** column of the summary table below says
how each section's rule is held:

- `construction`: the code is shaped so the rule cannot be broken;
- `machine: <test or file>`: a named check fails when it is broken;
- `prose`: only this document and review hold it.

`pkg/conformance` keeps the table honest:

| Test | What it checks |
|---|---|
| `TestPrinciplesCrosswalk` | section numbers are unbroken in both documents, every section has a row, and each row's **Universal §** names a real section or is **—** |
| `TestEnforcementLedger` | every `machine:` entry names a test or file that exists |
| `TestOpInverseWireRoute` | every operation's declared opposite is a real route |
| `TestRecordedParamsClaimed` | every recorded param has a reader in the node package |
| `TestNoWireShadowStructs`, `TestHandlersUseConfigConverters`, `TestIdenticalPairsUseDirectConversion` | the HTTP bodies of §46 |

When a rule says "when adding X, remember Y", ask what fails if Y is
forgotten. If nothing fails, the rule is held by prose only; make it a
check where that is possible.

---

# Tensions and Resolutions

The places where two principles pull against each other, and how each is
resolved, are in the "Tensions and Resolutions" part of
`DESIGN_PRINCIPLES.md`. They are not repeated here.

---

# Summary

The label in the fourth column is the one `DESIGN_PRINCIPLES.md` gives the
principle (for sections 43 to 45, which have none there, it is this
document's own), by the test in its legend: **P** = established practice, a general
idea with a name outside this system · **C** = conviction, a choice specific
to this architecture · **S** = style preference. Sections 43 to 45 have no
counterpart there and carry **—** in the last column.

The **Universal §** column is a mapping, not one-to-one: section 34 of
`DESIGN_PRINCIPLES.md` holds five rules that this document spreads over its
sections 34, 35 and 39.

| # | Section | What it holds | | Enforcement | Universal § |
|---|---------|---------------|-|-------------|-------------|
| 1 | The Node | The `Node` type, its three states, where the drift check is | C | construction | §1 |
| 2 | Three properties of one code path | Which code gives preview, offline build and drift | C | construction | §2 |
| 3 | The enforcement contract | `Node.op`, `render`, and what a new operation must bring | P | construction | §3 |
| 4 | SONiC is a database | The four databases, the tunnel, how a shell call is tagged | C | prose | §4 |
| 5 | Specs are intent; intent DB is authority | `NEWTRON_INTENT`, what the drift comparison covers, preparing a device | C | construction | §5 |
| 6 | Interface is the point of service | The `Interface` type, its records, interface kinds | C | prose | §6 |
| 7 | Network-scoped definition, device-scoped execution | The seven kinds of definition, scoped writes, the network floor | C | machine: loader.go | §7 |
| 8 | Scope boundaries | The three engines, who owns which data, one actor per device | C | prose | §8 |
| 9 | The opinion is in the pattern | The opinions newtron holds today | C | prose | §9 |
| 10 | Delivery over generation | Where each of the four guarantees is carried out | C | construction | §10 |
| 11 | The ChangeSet | The `ChangeSet` type and its four kinds of change | C | construction | §11 |
| 12 | Dry-run by default | `-x`, and how a preview leaves nothing behind | P | construction | §12 |
| 13 | Prevent bad writes | Preconditions, the schema, the YANG steps, the typed refusals | P | machine: schema.go | §13 |
| 14 | Verify writes, observe the rest | `ChangeSet.Verify` and the read methods | C | construction | §14 |
| 15 | Every operation has an opposite | The table of operations and opposites; how an opposite finds what to remove | P | machine: TestOpRegistrySanity, TestOpInverseWireRoute | §15 |
| 16 | Verb vocabulary | The verbs and what each is used for | C | prose | §16 |
| 17 | Operation granularity | Which things are resources, members, or content | C | prose | §17 |
| 18 | Write ordering and daemon settling | `tablePriority`, no sleeps, the recorded race | P | construction | §18 |
| 19 | Unified intent model | The fields of a record; `writeIntent` and `deleteIntent` | C | construction | §19 |
| 20 | On-device intent reconstructs expected state | The registry's manifest, export and replay, `TestOpRoundTrip` | C | machine: TestOpRoundTrip | §20 |
| 21 | Expected state is derived | `Drift`, the two modes of `Reconcile` | C | construction | §21 |
| 22 | What a record holds | Caller and recorded params; which opposites read copies | P | machine: TestOpRoundTrip, TestRecordedParamsClaimed | §22 |
| 23 | Bounded device footprint | One row per resource; nothing about the past on the device | P | prose | §23 |
| 24 | Policy vs infrastructure | Which tables are shared; how users are counted | P | prose | §24 |
| 25 | Content-hashed naming | How the hash is made, where it is used, five gaps today | P | construction | §25 |
| 26 | BGP peer groups | The three rows; which neighbours use a group | P | construction | §26 |
| 27 | Single owner | Which feature writes which table | P | prose | §27 |
| 28 | File-level cohesion | Which file holds what | P | prose | §28 |
| 29 | Pure config functions | The entry builders and how operations call them | P | prose | §29 |
| 30 | Respect abstraction boundaries | Operations on `Interface`, `Node` and containers | P | prose | §30 |
| 31 | Node as isolation boundary | One actor per device; the device lock | P | construction | §31 |
| 32 | Verb-first, domain-intent naming | The verbs for function names; `create` and `ensure` | S | prose | §32 |
| 33 | Public API boundary | The public and internal packages; how to add to the API | P | machine: TestAPICompleteness | §33 |
| 34 | Transparent transport | What a handler does | P | prose | §34 |
| 35 | Import direction, interface state, projection rebuild | Three structural rules and where each is held | P | construction | §34 |
| 36 | Normalize at the boundary | `NormalizeName` and the two places it is applied | P | construction | §35 |
| 37 | Platform patching | The test for a patch; a valid and an invalid example | C | prose | §36 |
| 38 | Observe behavior, don't trust schemas | The five steps before implementing a SONiC feature | P | prose | §37 |
| 39 | One mechanism per capability | Where each shared mechanism lives | P | prose | §34 |
| 40 | Greenfield | No shims; the API's version segment; what is costly to rename | C | prose | §38 |
| 41 | Multi-version readiness | Platform data and the three seams | P | prose | §39 |
| 42 | Testing discipline | Real SONiC, cold runs, no vacuous checks | P | prose | §40 |
| 43 | Intent DAG | Parents and children of a record; what `writeIntent` and `deleteIntent` refuse | C | construction | — |
| 44 | Kind-prefixed intent keys | The form of every record key | C | construction | — |
| 45 | Multi-parent rendering | The intended rule for showing a record with several parents; not working today | C | construction | — |
| 46 | HTTP API boundary | What a response carries; one definition of each body | C | prose | §41 |
| 47 | CONFIG_DB composite key is the identity | `KeyPattern`; update keeps the key | P | machine: device_ops_test.go | §42 |
| 48 | In-place update is delivered in place | `cs.Replace` against delete-then-add; the projection merge | P | machine: device_ops_test.go | §43 |
| 49 | An invariant declares its enforcement | The Enforcement column and the tests that check it | C | machine: TestPrinciplesCrosswalk, TestEnforcementLedger | §44 |
