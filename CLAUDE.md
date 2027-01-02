# Newtron Project — Claude Code Instructions

## Project Documentation

Read these before making design decisions or writing code in unfamiliar areas:

| Document | Path | Contents |
|----------|------|----------|
| Foundation patterns | `docs/newtron-foundation-patterns.md` | The twelve patterns that state what newtron is for; every principle names the pattern it serves |
| Design principles | `docs/DESIGN_PRINCIPLES.md` | Every principle: the rule, its reasons and its limits |
| newtron reference | `docs/DESIGN_PRINCIPLES_NEWTRON.md` | How newtron's code carries each principle out — packages, functions, tables, tests — and, under "State today", where the code does not yet do what the principle asks |
| newtron HLD | `docs/newtron/hld.md` | Architecture, verification primitives, Redis interaction model |
| newtron LLD | `docs/newtron/lld.md` | Type definitions, method signatures, package structure |
| Device LLD | `docs/newtron/device-lld.md` | CONFIG_DB/APP_DB/ASIC_DB/STATE_DB layer, SSH tunneling, ChangeSets |
| Pipeline Reference | `docs/newtron/unified-pipeline-architecture.md` | Unified pipeline: Intent → Replay → Render → [Deliver], end-to-end traces |
| Spec-Diff design | `docs/newtron/spec-diff-design.md` | **Proposed, not built** — separating "behind its specs" from "drifted"; why replay cannot produce the applied state (and why `recorded()` params are decided per-op, not by one rule); three candidate designs — a spec-directory digest (per device), a digest of each intent's declared inputs stamped when written (per operation), and applied values stamped at delivery (per field) — why they are alternatives rather than stages, the implementation plan for Design C, and the trigger to build |
| IRB Service Redesign | `docs/newtron/irb-service-redesign.md` | Ratified & implemented — IRB as first-class service delivery point; VLAN as membership container; per-member policy derived from binding + membership; §6/§20 amendments applied; phases C–G shipped and cold-validated. Its model sections (§3–§7) remain the canonical reference cited by code |
| newtron HOWTO | `docs/newtron/howto.md` | Operational patterns, provisioning flow |
| newtrun HLD | `docs/newtrun/hld.md` | E2E test framework design |
| newtrun LLD | `docs/newtrun/lld.md` | Step actions, suite mode, dependency ordering |
| newtrun HOWTO | `docs/newtrun/howto.md` | Writing scenarios, running suites |
| newtlab HLD | `docs/newtlab/hld.md` | VM orchestration, QEMU, bridge networking |
| newtlab LLD | `docs/newtlab/lld.md` | Deploy phases, state persistence, multi-host |
| newtlab HOWTO | `docs/newtlab/howto.md` | Deploying topologies, troubleshooting |
| newtlab API | `docs/newtlab/api.md` | newtlab-server HTTP endpoint reference |
| newt-server | `docs/newt-server.md` | Aggregated HTTP entry point — composes the three engines on one port |
| RCA index | `docs/rca/` | root-cause analyses — SONiC pitfalls and workarounds |
| AI Instructions | `docs/ai-instructions.md` | Behavioral directives scoped by activity phase |
| Code Review | `docs/code-review.md` | Procedural rules for diff-review tasks — angles, false-positive filter, confidence rubric |
| Editing Guidelines | `docs/editing-guidelines.md` | Documentation prose principles scoped by document type |

When encountering a SONiC-specific issue (config reload, frrcfgd, orchagent, VPP), check `docs/rca/` first — each file there documents one pitfall with its root cause and solution.

## First-Run Setup

On the first session in a fresh clone, detect that the project has not been set up
(no `bin/` directory, no SONiC image at `~/.newtlab/images/sonic-vs.qcow2`) and
automatically run the full setup sequence. Give the user status updates as each
step progresses.

1. Check prerequisites: Go 1.24+, KVM (`/dev/kvm`), QEMU (`qemu-system-x86_64`)
2. Build: `make build`
3. Download the SONiC community image:
   ```
   mkdir -p ~/.newtlab/images
   curl -fSL "https://sonic-build.azurewebsites.net/api/sonic/artifacts?branchName=202505&platform=vs&buildId=1057313&target=target/sonic-vs.img.gz" \
     | gunzip > ~/.newtlab/images/sonic-vs.qcow2
   ```

   (Pin to the `202505` stable branch — the same image `scripts/getting-started.sh` uses. The `master` build at any given moment may fail to boot or include behavior that hasn't been validated by the newtrun suites.)
4. Start the aggregated server: `bin/newt-server &` (runs newtron + newtrun + newtlab engines in one process on `:18080`; auto-discovers every `networks/<name>/topology.json` and registers each as a network; see [`docs/newt-server.md`](docs/newt-server.md)). Server must start before the deploy so `bin/newtlab deploy --monitor` can read live link telemetry — `newtlink` pushes per-link byte counters to newt-server every 5 seconds and the deploy monitor renders them. Wait ~2 seconds after the `&` then verify with `kill -0 <pid>` before proceeding.
5. Deploy a single-switch lab: `bin/newtlab deploy 1node-vs --monitor`
6. Run a first operation to prove it works. The CLI works on one network at a
   time; without `NEWTRON_NETWORK_ID` (or `-N`) it uses the network named `default`,
   which has no `switch1`. `device setup` writes the device record that a service
   attaches to; without it the service apply is refused.
   ```
   export NEWTRON_NETWORK_ID=1node-vs
   bin/newtron switch1 init
   bin/newtron switch1 device setup --bgp-asn 65001 --type LeafRouter --hwsku Force10-S6000 -x
   bin/newtron switch1 service apply Ethernet0 transit --ip 10.1.0.0/31 --peer-as 65002
   ```
7. Read `docs/using-claude-with-newtron.md` to orient for ongoing work

If any prerequisite is missing, tell the user what to install and stop — don't
attempt partial setup.

**Definitions in this document are specifications, not suggestions.** When a
section defines a term with precise meaning (e.g., "device is source of
reality," "intent round-trip completeness"), that definition is binding — it
overrides any natural-language interpretation of the phrase. Read the full
definition before applying the concept. If the intuitive reading and the
precise definition conflict, the precise definition wins.

**This file is a derivative, not the authority.** CLAUDE.md summarizes
principles from authoritative documents (`docs/DESIGN_PRINCIPLES.md`, which owns
every principle; `docs/DESIGN_PRINCIPLES_NEWTRON.md`, which says how newtron's code
carries each one out; `docs/newtron/unified-pipeline-architecture.md`;
`docs/ai-instructions.md`). When providing
architectural context to agents, always include the authoritative source — never
paraphrase from CLAUDE.md into agent prompts. When CLAUDE.md and an authoritative
document conflict, the authoritative document is correct and CLAUDE.md is stale.
See `docs/ai-instructions.md` §20 for the full precedence hierarchy.

**Two principles documents, two jobs.** `DESIGN_PRINCIPLES.md` states each
principle. `DESIGN_PRINCIPLES_NEWTRON.md` (the *reference*) does not restate it; it
names the code that carries it out. Where the two seem to differ on a rule,
`DESIGN_PRINCIPLES.md` is right.

**Section numbers.** The two documents do not number their sections alike.
Each heading below names both. A bare `§N` in this file and in code comments is a
section of the reference, and the first line of that section names the section of
`DESIGN_PRINCIPLES.md` that holds the principle.

**The code does not yet do everything the principles ask.** When code and a
principle differ, look first for a statement of it in the two principles documents
(in the reference, under "State today"): the difference may be known and waiting for
a decision. `docs/ai-instructions.md` §20 says what to do with one that is not.

**Names.** *Intent specification* = the spec files. *Deployed intent* = the
`NEWTRON_INTENT` records on a device. *Expected configuration* = what newtron
computes a device should hold (the *projection* in code). *Actual configuration* =
the device's CONFIG_DB.

## Device Is Source of Reality

*Principle: `DESIGN_PRINCIPLES.md` §1, §5, §19–§22. In newtron: the same sections of
`DESIGN_PRINCIPLES_NEWTRON.md`.*

In actuated mode, the device's own NEWTRON_INTENT records are the authority for what
is deployed. The projection is derived by replaying those records with the current
specs. External CONFIG_DB edits are drift.

Key implications:
- **Preconditions and "already done" checks read the Node's own state** — its intent
  records and its projection — never the device's CONFIG_DB.
- **Drift guard refuses writes** when the device's owned tables diverge from the
  projection. A device that holds no intent records, whatever the reason, is
  rebuilt from `topology.json`, with a reconcile afterwards if rows remain that
  `topology.json` does not carry; the guard does not run on it (reference §21).
- **Reconcile removes drift** — delta (`ApplyDrift`, only the differences) or full
  (`ConfigReload` + `ReplaceAll`). No promise is made that a reconcile is
  non-disruptive.
- **The network converges to the specification, but not by itself.** The goal is to
  get there without disrupting a production network. A deployed definition is
  not edited in place: the service is removed first, or a new definition is made and
  interfaces moved to it. The exception is content that is content-hashed (§25).
  If a deployed definition is changed anyway — on purpose or not — newtron resists
  further change on the affected devices, and the operator decides: reconcile to
  the change, which can disrupt, or restore the original definition, which does not
  (`DESIGN_PRINCIPLES.md` §21). Do not call the changed value a mistake.
- **A record holds its own values and refers upward** for a value that comes from a
  higher level (a definition, the node, the network). Looking upward is the general
  rule. Cleanup is the one deliberate exception: a record also keeps a copy of the
  higher-level values its opposite needs, as a safeguard, and a reverse operation
  reads that copy, not the specs. The copy is not a second authority for the value.
  (State today: the copy is rewritten on every projection rebuild, so it does not yet protect a
  cleanup after a spec edit — reference §5.)
- **InitDevice is the one exception** — reads actual CONFIG_DB before any intents exist.
- **No brownfield.** On a device it manages, newtron owns every table in the
  ownership map below (for `PORT`, only the fields it sets).

## Intent Round-Trip Completeness

*Principle: `DESIGN_PRINCIPLES.md` §20 (On-Device Intent, with the Specs,
Reconstructs Expected State). In newtron: `DESIGN_PRINCIPLES_NEWTRON.md` §20.
Enforcement is machine-checked — this section says where.*

Every caller param that affects CONFIG_DB must survive the round-trip
(writeIntent → IntentsToSteps → ReplayStep); values re-resolved from specs at
replay time are re-derived, not stored. This is no longer a manual checklist:

- **The manifest** lives in `pkg/newtron/network/node/op_registry.go` — one
  `OpSpec` per operation declares its params (caller vs recorded), inverse
  verb, scope, replay, and export. The registry is the single owner of
  operation-level knowledge; there is no ReplayStep switch to keep in sync.
- **The enforcement** is `TestOpRoundTrip` (node package): drives every
  registered op with all caller params non-default, exports, replays onto a
  fresh node, and requires exact intent-DB + projection equality, manifest
  conformance, and export idempotence.

When adding an operation: write the op method (with `writeIntent`), add its
`OpSpec` to the registry, and add it to the round-trip sequence — the coverage
guard fails until you do, and a dropped param fails as a field-level diff.

## Platform Patching Principle

*Principle: `DESIGN_PRINCIPLES.md` §36. In newtron: `DESIGN_PRINCIPLES_NEWTRON.md` §37.*

**You MAY patch code that has a bug** — fix the broken behavior so it works as the
community intended. **You may NOT reinvent a feature** differently from how the
community intended it to work. The test: does the fix use the same CONFIG_DB signals
and perform the same intended actions? If it introduces a new table or replaces the
community mechanism, it's reinvention.

## Single Owner Per Data Object

*Principle: `DESIGN_PRINCIPLES.md` §27. In newtron: `DESIGN_PRINCIPLES_NEWTRON.md` §27.*

Every data object that admits no multi-writer story has exactly one owner.
A CONFIG_DB table is one kind of data object; spec files, lab runtime state,
and test-run state are others. Two writers operating against an implicit
shared schema diverge silently the moment either evolves; the inconsistency
surfaces later, somewhere unrelated.

**CONFIG_DB tables — ownership map.** Each table is written by one feature, which
is a pair of files in `pkg/newtron/network/node`: `<feature>_ops.go` holds the
operations and `<feature>_config.go` holds the functions that build the entries.

```
vlan        → VLAN, VLAN_MEMBER, VLAN_INTERFACE, SAG_GLOBAL
vrf         → VRF, STATIC_ROUTE, BGP_GLOBALS_EVPN_RT
bgp         → BGP_GLOBALS, BGP_NEIGHBOR, BGP_NEIGHBOR_AF,
              BGP_GLOBALS_AF, ROUTE_REDISTRIBUTE, DEVICE_METADATA,
              BGP_PEER_GROUP, BGP_PEER_GROUP_AF
evpn        → VXLAN_TUNNEL, VXLAN_EVPN_NVO, VXLAN_TUNNEL_MAP,
              SUPPRESS_VLAN_NEIGH, BGP_EVPN_VNI
acl         → ACL_TABLE, ACL_RULE
qos         → PORT_QOS_MAP, QUEUE, DSCP_TO_TC_MAP, TC_TO_QUEUE_MAP,
              SCHEDULER, WRED_PROFILE  (contested — see below)
interface   → INTERFACE, PORTCHANNEL_INTERFACE, and the fields it sets on
              PORT rows (the rows themselves are the platform's)
baseline    → LOOPBACK_INTERFACE
portchannel → PORTCHANNEL, PORTCHANNEL_MEMBER
intent      → NEWTRON_INTENT  (intent_ops.go)
service     → ROUTE_MAP, PREFIX_SET, COMMUNITY_SET
```

**The six QoS tables have a second claimant.** `config qos reload` deletes and
re-renders them rather than merging, so it and newtron are mutually destructive
there — and it also clears `BUFFER_*` / `CABLE_LENGTH`, which newtron cannot see
cleared. **Never give a newtron-managed device QoS through `config qos reload`.**
Mechanism and consequences: `DESIGN_PRINCIPLES_NEWTRON.md` §27.

**Cross-engine data objects:**

- **Specs** (network.json, topology.json, nodes/*.json, zones/*.json, and the platform definitions in `platforms/*.json`) — newtron is the owner; consumers reach the data through `/newtron/v1/networks/...`. Opening the JSON files from another engine is the §27 violation.
- **Lab runtime state** (LabState, NodeState, LinkState) — newtlab is the owner; consumers reach the data through `/newtlab/v1/labs/...`. Reading `~/.newtlab/labs/<name>/state.json` from another engine is the §27 violation.
- **Test run state** — newtrun is the owner; consumers call `/newtrun/v1/runs/...`.

When adding new state of any kind — new CONFIG_DB writes, new spec fields, new runtime allocations — check who already owns it. Never add a second writer.

## The Interface Is the Point of Service

*Principle: `DESIGN_PRINCIPLES.md` §6. In newtron: `DESIGN_PRINCIPLES_NEWTRON.md` §6.*

The interface is the point of service delivery, unit of lifecycle (apply/remove/refresh),
unit of state (one binding or none), and unit of isolation. `ApplyService` lives on
Interface, not Node. Interface delegates to Node for infrastructure.

## Respect Abstraction Boundaries

*Principle: `DESIGN_PRINCIPLES.md` §30. In newtron: `DESIGN_PRINCIPLES_NEWTRON.md` §30.*

When an abstraction exists (Interface, Node), callers MUST use it. Interface-scoped
operations are methods on Interface. Config methods belong to the object they describe.
Node convenience methods delegate, not duplicate. Abstractions > raw code efficiency.

## Pipeline-First Explanations

When explaining how something works, describe its position in the pipeline: what
feeds it, what it feeds, and which stage it belongs to. Never describe a component
in isolation. The pipeline reference is `docs/newtron/unified-pipeline-architecture.md`.
One pipeline: Intent → Replay → Render → [Deliver].

## Domain-Intent Naming

*Principle: `DESIGN_PRINCIPLES.md` §32. In newtron: `DESIGN_PRINCIPLES_NEWTRON.md` §32.*

Function names describe **domain intent**, not implementation. CONFIG_DB words
("entry", "sub-entry") belong in comments, not names. The one suffix in use is
`Config` on an entry builder: `createVlanConfig`, `assignIpAddressConfig`.

## Abstract Node — Same Code Path, Three States

*Principle: `DESIGN_PRINCIPLES.md` §1, §2. In newtron: `DESIGN_PRINCIPLES_NEWTRON.md`
§1, §2. See `docs/newtron/unified-pipeline-architecture.md` §8 for projection rebuild.*

The Node operates in three states — same code path, different initialization:

- **Offline**: `NewAbstract` — empty projection, no device; intents come from the
  steps in topology.json and the session's operations
- **Connected**: as offline, plus `ConnectTransport`. This state exists for a build
  or a rebuild, which replaces what the device held, so there is no drift to check
- **Actuated**: `InitFromDeviceIntent` — intents from the device's NEWTRON_INTENT,
  drift guard active

Key implementation entry points:
- `NewAbstract()` — empty projection, no device
- `InitFromDeviceIntent()` — actuated mode from device NEWTRON_INTENT
- `RebuildProjection(ctx)` — runs at the start of every unit of work
  (`NodeActor.rebuildNode`, called from `NodeActor.execute`)
- `Execute(ctx, opts, fn)` — Lock/Unlock wrapper, dry-run via intent snapshot/restore
- `Reconcile()` — delta (`DiffConfigDB` + `ApplyDrift`) or full (`ConfigReload` +
  `ReplaceAll`); it skips the drift guard, because removing drift is its purpose

## Separation of Concerns — File-Level Ownership

*Principle: `DESIGN_PRINCIPLES.md` §28, §29. In newtron: `DESIGN_PRINCIPLES_NEWTRON.md`
§28, §29.*

A reader should guess where a feature is implemented by looking at file names.
A feature's operations are in `<feature>_ops.go`; its entry builders are plain
functions in `<feature>_config.go` that take names and values, return entries, and
do not read the Node. `pkg/newtron/network/topology.go` = build orchestration (never
inline CONFIG_DB keys). Service application (`ApplyService` in `service_ops.go`)
calls the owning feature's builders for the per-table entries it needs.

## Verb-First Naming

*Principle: `DESIGN_PRINCIPLES.md` §16, §32. In newtron: `DESIGN_PRINCIPLES_NEWTRON.md`
§16, §32.*

Action names MUST put the verb first: `createVlan` not `vlanCreate`. Operation verbs
and their opposites: create/delete, add/remove, bind/unbind, apply/remove,
configure/unconfigure, set/clear; `setup-` (the baseline) and `update-` (an in-place
change) have no opposite of their own. Internal helpers add destroy, enable, disable,
assign, unassign, generate and ensure. `create…` writes a record or row and has a
nameable reverse; `ensure…` guarantees a mode or state and writes no record.
Noun-only names are reserved for types, constructors, key helpers, predicates and
plain accessors.

## Operational Symmetry

*Principle: `DESIGN_PRINCIPLES.md` §15. In newtron: `DESIGN_PRINCIPLES_NEWTRON.md` §15.*

Every forward action MUST have a reverse. Forward + reverse added in the same commit.
The opposite of each operation is named in one place, `Inverse` in its `OpSpec`
(`op_registry.go`). The device baseline (`setup-device`) is the sole exception: it has
no opposite of its own, and the device is rebuilt as a whole. All change moves
forward — going back is running opposites, never restoring a saved configuration.

What a removal takes with it:

- **A shared object lives as long as it has users** — created with the first, removed
  with the last. Reverse operations check for remaining users before deleting one.
- **A primitive removed on its own removes only itself.** Removing a port's VLAN
  membership leaves the VLAN.
- **A service is a small orchestration of primitives, and cleanup is part of it.**
  Anything that falls into a service's context is acted on by the service's cleanup,
  whether or not it existed before the service was applied. There is no marker for
  who made it. "It is not advisable to take apart the members of a service
  composite" (`docs/newtron-foundation-patterns.md`, pattern 4).
- **Refuse, naming the dependents.** When the last service using a thing is removed
  and something an operator attached to that thing by a primitive remains — a member
  port on its VLAN, a static route in its VRF, a BGP peer on its address — the
  removal is refused and the refusal names what remains. (State today: the VLAN and
  IRB-gateway cases leave the thing standing instead — reference §24.) Removing
  dependents by force is not designed yet; do not add it.

Forward/reverse is one of three symmetry axes `DESIGN_PRINCIPLES.md` §15 covers ("Symmetry is an axis, not
a direction"): every write also needs a matching read (a dimension or field on a
write must reach every read/list/query — see `ai-instructions.md` §24), and every
load-time check needs a matching write-time check (the writer rejects what the
loader would reject, from one shared validator).

## Public API Boundary Design

*Principle: `DESIGN_PRINCIPLES.md` §33. In newtron: `DESIGN_PRINCIPLES_NEWTRON.md` §33.*

`pkg/newtron/` is the public API; `network/`, `network/node/`, `device/sonic/` are
internal. All external consumers import only `pkg/newtron/`. The CLI, newtrun,
newtlab and newtcon all reach newtron through the same interface, the HTTP API
(`pkg/newtron/client`). (State today: ten files import internal packages — listed in
reference §33.) Public types use domain
vocabulary; operations accept names (strings), API resolves specs internally. When
adding new API surface: define public type in `types.go`, add method to the
appropriate wrapper, convert internal types at the boundary.

## Redis-First Interaction Principle

*Principle: `DESIGN_PRINCIPLES.md` §4. This section adds the tagging procedure.*

All device interaction MUST go through SONiC Redis databases. When CLI/SSH is
unavoidable, tag the call site:

```go
// CLI-WORKAROUND(id): <what this does>.
// Gap: <what Redis/SONiC lacks>.
// Resolution: <what upstream change would eliminate this>.
```

- **Workaround** — Redis could provide this but doesn't today. Tag with `CLI-WORKAROUND`.
- **Inherent** — Will always require CLI (e.g., `config save`, `docker restart`). No tag needed.

Before adding any `session.Run()` or `ExecCommand()`: check Redis first, use the
Redis path if available, tag the CLI path if not.

## CONFIG_DB Replace Semantics — Teardown vs In-Place

*Principle: `DESIGN_PRINCIPLES.md` §43 (In-Place Update Is Delivered In Place). In
newtron: `DESIGN_PRINCIPLES_NEWTRON.md` §48. This section adds the mechanics.*

A CONFIG_DB row-replace is one of two **opposite intents**, and the delivery
must match the intent (§48) — a SONiC daemon re-reads the key on each keyspace
notification, so whether it ever observes the key **absent** determines whether
state is torn down.

- **Teardown-replace** (`RefreshService`, re-provisioning) uses `DEL`+`HSET`:
  Redis `HSET` merges into an existing hash and does not remove old fields, so
  the `DEL` is required both to clear ghost fields AND so the daemon **sees the
  removal** and cleans up its internal state. Stripping the delete — as the
  former `DeduplicateRefresh` did — leaves ghosts and strands daemon state. Apply
  preserves the delete+add order.

- **In-place update** (`update-*`) uses `cs.Replace` — a **field diff** against
  the current row (`HSET` changed fields, `HDEL` removed fields, **never `DEL`
  the key**). The key is never absent, so the daemon observes an edit, not a
  remove+add: no BGP session flap, no FIB gap (measured — see `docs/rca/048`).
  Do NOT "fix" this by making `ChangeSet.Apply` batch same-key DEL+ADD atomically
  — that would silently make teardown-replace hitless and strand daemon state.
  The intent lives in the caller's verb (`cs.Replace` vs `cs.Deletes`+`cs.Adds`),
  not in an apply-layer heuristic.

- **The projection mirrors the wire.** `render` merges an in-place modify into
  the projection's existing row, because that is what the device's `HSET` will
  do. A typed hydrator rebuilds its struct from the fields it is handed, so
  handing it a partial modify would drop every field the modify omits — the
  projection would then hold less than the device and the next drift read would
  report a divergence nobody caused. Hash-merge tables were always immune; the
  typed ones needed the rule. `cs.Replace` still clears the row first: it must
  become exactly the new fields.

- **Verification checks final state only.** `verifyConfigChanges` computes the
  last operation per key; a key deleted then re-added is verified as "should
  exist with new fields," not "should be deleted." (A `cs.Replace` field diff
  verifies the same way — the row should exist with the new fields.)

## CONFIG_DB Schema Validation (YANG-Derived)

*Principle: `DESIGN_PRINCIPLES.md` §13. In newtron: `DESIGN_PRINCIPLES_NEWTRON.md` §13.
This section adds the YANG workflow and hydrator completeness rule.*

Schema is fail-closed — unknown tables/fields are errors. YANG is the authority for
value constraints. When adding a new CONFIG_DB table or field:

1. Fetch the YANG model from `sonic-yang-models/yang-models/`
2. Add to `schema.go` with a `// YANG:` comment citing the source
3. Update `yang/constraints.md` with the new table/field
4. Add test cases in `schema_test.go`

**Hydrator field completeness.** Every field written by a config generator must exist
in three places: `schema.go` (validation), the typed struct in `configdb.go`
(representation), and the hydrator in `configdb_parsers.go` (wire → struct). A field
missing from the hydrator is silently dropped during projection rebuild, causing false
drift on a correctly-configured device. Missing any one is a bug.

**Hydrators reassign; partial writes are merged before they get there.** A typed
hydrator builds its struct from the fields it is handed, so an entry must carry the
complete row. Config generators satisfy this (they emit whole rows); an in-place
modify does not, and `render` merges it against the current row first — see §48.

## CONFIG_DB Write Ordering and Daemon Settling

*Principle: `DESIGN_PRINCIPLES.md` §18. In newtron: `DESIGN_PRINCIPLES_NEWTRON.md` §18,
with the dependency chains.*

Which orderings matter is not settled once: there is no dependency solver, the order
is written by hand in each primitive, and each case where SONiC needs a particular
order is learned on a real device, honoured, and recorded as an RCA. The set grows as
SONiC changes.

Config functions return entries in dependency order (parents before children). Reverse
operations delete in opposite order. Never use `time.Sleep` between writes — within one
delivery ordering is structural. Across a daemon boundary it is not orderable at all:
that dependency needs a `pollUntil` on the fact it waits for (RCA-037). Either way the
wait is on a fact, never a clock — suites verify settling the same way. Daemon races are
documented as RCAs.

## Unified Naming Convention for CONFIG_DB Keys

*Principle: `DESIGN_PRINCIPLES.md` §35. In newtron: `DESIGN_PRINCIPLES_NEWTRON.md` §36.*

ALL UPPERCASE, `[A-Z0-9_]` only. Hyphens → underscores. No redundant kind in key
(table name carries it). Numeric IDs concatenated: `VNI1001`, `VLAN100`.

## Normalize at the Boundary

*Principle: `DESIGN_PRINCIPLES.md` §35. In newtron: `DESIGN_PRINCIPLES_NEWTRON.md` §36.*

Names normalized **once, at spec load time**. After loading, all map keys, cross-references,
and CONFIG_DB key names are canonical. Operations code never calls `NormalizeName()`.

## Definition Is Network-Scoped; Execution Is Device-Scoped

*Principle: `DESIGN_PRINCIPLES.md` §7. In newtron: `DESIGN_PRINCIPLES_NEWTRON.md` §7,
including the network-floor invariant for scoped writes.*

Specs exist at the network level, independent of any device. A node's view of its
specs (`Network.ResolveNodeSpecs`) is resolved at the start of every operation
and never kept between operations — no snapshot, no fallback; writes to the specs
a node resolves publish an edited copy and never edit a published spec in place.
In newtrun, network-level steps call `r.Client.*` directly (no `devices:` field).

**Scoped writes (network-floor invariant).** Specs are authored at network, zone,
or node scope via `scope`/`scope_instance` on the write endpoints (absent ⇒
network) — "flat at the boundary, hierarchical underneath." A resource may exist
at zone/node scope **only if it also exists at network scope** (an override rests
on a base), which keeps resolution total — no reference dangles from any device's
perspective. Consequences: forward ref checks stay network-scoped (unchanged);
deleting an override is free (consumers fall back to the base); deleting the
network base, or a zone/profile still holding overrides, is refused while
referenced anywhere or overridden below (`*util.ConflictError` → 409, bottom-up
per §15). Scope is read-only provenance on `GET /spec-instances` and is declared
in the schema (`scope` enum + scope-conditional `scope_instance` ref).

## Policy vs Infrastructure — Shared Object Lifecycles

*Principle: `DESIGN_PRINCIPLES.md` §24, §25. In newtron: `DESIGN_PRINCIPLES_NEWTRON.md`
§24, §25.*

Shared objects are created with the first user and removed with the last; who still
uses one is worked out from the intent records each time, and no count is stored.

Content-hashed naming is the pattern for a shared definition that changes while
services using it are deployed. The object's name ends in eight hex characters of a
SHA-256 over the fields written, so a changed definition renders a new object beside
the old one, and deployed services keep theirs until refreshed. Objects that refer to
each other are hashed bottom up.

- **Where it applies:** a service's filter (`ACL_TABLE`, `ACL_RULE`). Route policy
  (`ROUTE_MAP`, `PREFIX_SET`, `COMMUNITY_SET`) uses the same naming, but how a
  route-policy change is rolled out is not settled.
- **QoS is not content-hashed.** A deployed QoS policy follows the general rule: it
  is not edited while deployed.
- **Content is not membership.** The rules of a content-hashed ACL are its content
  and are part of its hash. The members of a port channel or a VLAN are separate
  records with their own operations. Do not treat one as the other, and do not build
  a second way of realizing what a content-hashed object already does.
- **State today:** five known differences from the principle are listed in reference
  §25, including that deployed objects do not yet stay as deployed after a spec edit.

## BGP Peer Groups — Native Sharing Mechanism

*Principle: `DESIGN_PRINCIPLES.md` §26. In newtron: `DESIGN_PRINCIPLES_NEWTRON.md` §26.*

Service BGP neighbors reference a `BGP_PEER_GROUP` named after the service. Peer groups
are created on first `ApplyService` and deleted with the last consumer. Topology-level
underlay peers do NOT use peer groups.

## Allowed Commands

These are routine project commands that do not require confirmation:

### Go Toolchain
- `go build -o bin/<tool> ./cmd/<tool>`
- `go test ./... -count=1` (and per-package variants)
- `go vet ./...`
- `go run`, `go mod tidy`, `go get`, `go list`, `go doc`, `go version`

### Git
- `git status`, `git diff`, `git log`, `git add`, `git commit`, `git push`
- `git mv`, `git rm`, `git format-patch`, `git reset`, `git am`

### Project Binaries
- `bin/newtlab`, `bin/newtlab-server`, `bin/newtron`, `bin/newtron-server`, `bin/newtrun`, `bin/newtrun-server`, `bin/newt-server`, `bin/newtlink` (all subcommands)

### Make
- `make build`, `make test`, `make lint`, `make tools`

### Misc
- `ls`, `stat`, `file`, `wc`, `chmod`, `ln`
- `pgrep`, `pkill`, `ps`
- `ssh`, `sshpass`, `ssh-keygen`, `nc`, `socat`, `curl`, `ping`
- `qemu-img info`, `qemu-img convert`

### Web Access
- `WebSearch` (always allowed)
- `WebFetch` for: `github.com`, `raw.githubusercontent.com`, `containerlab.dev`, `hackmd.io`, `sonic.software`, `deepwiki.com`, `r12f.com`

## Diagrams

ASCII diagrams in markdown files are generated with `graph-easy`, never hand-drawn.

### Setup

- Install: `make tools` (installs graph-easy to `~/perl5/`; works on Linux and macOS)
- Source files: `docs/diagrams/*.dot` (Graphviz DOT syntax)
- Render: `graph-easy --from=dot --boxart < file.dot`

### Workflow

1. Edit the `.dot` source file in `docs/diagrams/`
2. Render with `graph-easy --from=dot --boxart < file.dot`
3. Paste the rendered output into the markdown code block
4. Commit both the `.dot` source and the rendered output

### Box Padding

Graph::Easy has no padding attribute. Control box size with whitespace in node names:

- **Vertical padding**: `\n` adds blank lines above/below the label.
  Use `\n` before the text for top padding, `\n\n` after for bottom padding.
- **Horizontal padding**: spaces inside the label widen the box.
- **Standard pattern**: `"\n  Label  \n\n"` gives 1 blank line top, 1 blank line
  bottom, 2 spaces on each side.
- **Multiline labels**: `"\n  Line 1  \n  Line 2  \n\n"` (e.g., newtron + (client)).
- All boxes in a diagram should use the same padding pattern for consistency.

### Layout Control

Graph::Easy supports layout hints that DOT alone cannot express. When the DOT
`rankdir` and edge ordering aren't sufficient, use Graph::Easy's native syntax
(`.ge` files) with these attributes:

- **Same-row placement**: `[ A ] { rank: same; } [ B ] { rank: same; }`
- **Edge port control**: `[ A ] --> { start: east; end: west; } [ B ]` forces
  a horizontal connection (right side of A to left side of B).
  Compass directions: `north`, `south`, `east`, `west`.

### Rules

- Never hand-draw ASCII art — the tool handles all alignment.
- Every diagram in a markdown file must have a corresponding source file in
  `docs/diagrams/`. The source file is the record of intent; the rendered
  ASCII in the markdown is the output.

## Build Convention

Always `go build -o bin/<tool> ./cmd/<tool>` before testing — `go run` compiles to a temp dir and breaks sibling binary resolution.

## Static Analysis

CI runs `go vet` (and a `gofmt` check). `make lint` runs staticcheck, pinned and
fetched on demand — no install step. It is not in CI; run it before a review.

## Model Routing

*Rule: `docs/ai-instructions.md` §17. Read it before dispatching a subagent.*

The lead model is the latest Fable model (today Fable 5.2, `claude-fable-5-2`).
Mechanical subagents run on the latest Opus model (`model: "opus"`, today Opus 5.6).
Work is mechanical only when the sites to act on and what to do at each are already
stated: read-only search with stated criteria, applying specified edits, build/test/
commit cycles, specified doc updates. Everything else stays with the lead model,
including refactoring across files and edits across the handler/client/test-suite
boundaries even when specified. If it is unclear, it is not mechanical.

## Greenfield — No Backwards Compatibility

*Principle: `DESIGN_PRINCIPLES.md` §38, §39. In newtron: `DESIGN_PRINCIPLES_NEWTRON.md`
§40, §41.*

No compatibility shims, no deprecated aliases. Delete, don't deprecate. Exception:
multi-SONiC-release support is multi-platform, not backwards compatibility (§41).

**The HTTP API.** Routes carry a version segment (`/newtron/v1/`, `/newtlab/v1/`,
`/newtrun/v1/`) as a provision for the future. There is one version of each today
and no rule on versioning; newtron and newtcon change together. Do not design API
versioning: how the API should evolve is to be taken up once there is a
production-worthy core implementation of newtron.

## Regression Prevention

**Never break a feature that was previously working.**

Before making any change to `service_ops.go`, `*_ops.go`, or any shared code path:
1. List which service types and test scenarios exercise that code path
2. Verify that changes to the broken path do not affect the working paths
3. Run `go test ./...` after every change and confirm all previously passing tests still pass
4. If a change is required that affects a shared code path, explicitly document which
   working features are at risk and how they are protected

Tracking what was working (update this as test suites are validated):

**Principles repair 2026-12-30 (docs only, no code change, no suite run)**: the
entries below record what the code did when each sweep ran. They are not the rule.
Three rulings made in this repair differ from behaviour recorded below, and the code
has not been changed to match: (1) an irb service's removal should follow the same
last-user check as a bridged service's — the "irb leaves its own VLAN/L2VNI standing"
exception in the 2026-07-16 entry is no longer intended; (2) removing the last
service while something an operator attached by a primitive still depends on what
the service created is refused, naming the dependents; (3) a primitive removed on
its own removes only itself. The "no provenance flag" decision in the 2026-07-16
entry stands. Each difference is listed under "State today" in
`DESIGN_PRINCIPLES_NEWTRON.md` §24.

**Full-sweep 2026-12-11 (typed refusals + registry-owned reverse, #538/#537, branch fix/typed-refusals-and-reverse-op)**:
all 13 suites, both platforms, cold deploys for every lab-backed suite, each lab destroyed as
its suites finished, auth suites under the enforced-auth server. **198 scenarios — 197 passed,
0 failed, 1 by-design skip (L2c-round-trip)**, first attempt, no fixes: 2node-vs-primitive 25/25
(9m38s), 2node-vs-service 7/7, 2node-vs-drift 7/7, 2node-vs-drift-actuated 8/8,
2node-ngdp-primitive 22/22, simple-vrf-host 5/5, 2node-ngdp-service 6/6, 3node-ngdp-dataplane
8/8, 1node-vs-basic 9/9, 1node-vs-architecture 32/32 (48m59s), 1node-vs-auth-deployed 3/3,
1node-vs-config 29/29 and 1node-vs-auth 36/37+1 skip (loopback). Validates on devices that
retyping every node-package refusal (precondition / ConflictError / ValidationError /
NotFoundError) changed no successful path: replay still skips exactly the precondition kind,
setup-device's up-front BGP-identity check passes on every provisioned node, the L2-only
routing rule moved into the spec validator rejects no repo spec, and removing
`ChangeSet.ReverseOp` (plus the `delete-acl-rule` → `remove-acl-rule` rename) leaves
acl-lifecycle and every teardown green. Suites assert no status codes, so the new 409/400/404
mapping is pinned by `api.TestRefusalStatus`, not by this sweep.

**Full-sweep 2026-10-05 (interface teardown cleanup, branch refactor/interface-teardown-graph)**:
all 13 suites, both platforms, cold deploys for every lab-backed suite, auth suites under
the enforced-auth server. **201 scenarios — 200 passed, 0 failed, 1 by-design skip
(L2c-round-trip)**: 2node-vs-primitive 25/25, 2node-vs-service 7/7, 2node-vs-drift 7/7,
2node-vs-drift-actuated 8/8, 2node-ngdp-primitive 22/22, simple-vrf-host 5/5,
2node-ngdp-service 6/6, 3node-ngdp-dataplane 8/8, 1node-vs-basic 9/9,
1node-vs-architecture 32/32, 1node-vs-config 29/29, 1node-vs-auth 36/37+1 skip,
1node-vs-auth-deployed 3/3. Validates unconfigure-interface removing DAG leaves through
each record's own reverse, the VLAN-membership and routed-association owners, the
shared IRB teardown, typed refusals, and a routed association and a routed service
refusing each other on one interface. Every failure on the way was a scenario, none the
product: six primitive steps sent an empty configure-interface (now a 400) only to
create the identity record that every operation now creates itself — dropped, and
each scenario instead asserts the identity is reaped with its last record; that check
then caught interface-props never clearing the admin_status it set, a leak the old
trailing unconfigure-interface had hidden. **Process note:** the #535 sweep below ran 9
of the 13 suites; a "sweep" in this ledger means all 13.

**Interface association sweep 2026-10-04 (#535, branch feat/interface-association-model)**:
`interface|<port>` is now the port's identity only; its VLAN membership
(`interface|<port>|vlan|<id>`, untagged or tagged) and its routed association
(`interface|<port>|routed`) are their own records, so the order things are put on a
port no longer matters ("parents mismatch" gone) and removing a bridged service
removes its membership even when the port carries other records. **Cold, both
platforms, all green — 2node-vs-primitive 25/25, 2node-vs-service 7/7, 2node-vs-drift
7/7, 2node-vs-drift-actuated 8/8, 2node-ngdp-primitive 22/22, 2node-ngdp-service 6/6,
1node-vs-basic 9/9, 1node-vs-architecture 32/32 (49m6s), 1node-vs-config 29/29
loopback** (145 scenarios). **The first cold run caught a bug the unit tests had
missed:** a PortChannel's IP replayed before the PortChannel existed, because the
routed record's only parent is the LAG's `interface-init` identity, which replay
skips — so the drift guard saw two missing `PORTCHANNEL_INTERFACE` rows and refused
every later write on that switch. Replay ordering now passes through skipped
side-effect records to their parents; `TestOpRoundTrip` gained a routed-LAG step that
fails without the fix.

**Design-principles audit arc 2026-09-21 (PRs #480–#485, issue #486; docs/process only, no suite run)**:
a two-round external review of `DESIGN_PRINCIPLES.md` + `DESIGN_PRINCIPLES_NEWTRON.md`,
every finding verified against code (not the reverse), corrected the docs and
hardened the process. Findings were sorted by kind, and that sort is the reusable
lesson (memory `feedback_false_vs_taste_reviews`): **false → fixed** — the thesis
overclaimed ("separation is the disease"); "one transaction" was false
(`ChangeSet.Apply` is a sequential per-entry loop, only the composite/reconcile
path is MULTI/EXEC via `TxPipeline`); §18 "ordering not timing" was wrong (the
single pipeline *causes* the intfmgrd/vrfmgrd race, RCA-037; intfmgrd does not
retry); `SetProperty` is not reverseless (has `clear-property`); the
rollback-history / `DefaultMaxHistory` store is unbuilt (`NEWTRON_HISTORY` has no
writer); §8 spec-directory integration was a pre-#27 fossil (engines reach specs
via HTTP, ssh_port resolved from newtlab at connect); drift scope now stated
(owned tables, skips PORT/DEVICE_METADATA). **Author's own contracts → enforced**
(editing-guidelines §43/§4, Highest tier) — implementation-symbol names out of
the concept doc, worst verbatim-copy twin sections de-duplicated (verbatim
paragraphs 45%→38%, doc −131 lines). **Taste/architecture → surfaced, not
imposed** — declined the reviewer's "cut to ~15 convictions"; filed the three-way
intent-diff (separate spec-evolution from device-drift) as #486 for an
accept/defer decision, no principles edit. Discipline added from failures this
arc exposed in the work itself: **ai-instructions §26** (verify call-path/structure
with the code graph / gopls `findReferences`, not a substring match — a
grep-and-generalize shipped the false atomicity claim; gopls call-hierarchy is
flaky here, `findReferences`+body-reads are the reliable moves), **§11** extended
to *completeness* claims, **editing-guidelines §46** (paired concept/applied docs
change together — the crosswalk proves a mapping exists, not that the two agree;
twin lag was caught only by a separate audit both times). `go build` /
`go test ./pkg/conformance` (TestPrinciplesCrosswalk) / doc-links green throughout.

**VRF-as-member cold sweep 2026-07-19 (branch fix/vrf-interface-mode-ipvpn-membership)**:
a VRF is now a **member** of an IP-VPN, not the VPN itself — interface-mode
`vrf_type=interface + ipvpn` is valid (reverted the wrong #449). VRFs are named
after the **service** (`Vrf_<SERVICE>` shared / `Vrf_<SERVICE>_<E|P|V##>` interface,
single-letter interface), not the ipvpn; `vrf bind-ipvpn <vrf-name> <ipvpn>` takes
the VRF explicitly (ipvpn-derived naming deleted); `vrf_type` immutable. IFNAMSIZ
enforced (RCA-052): service-name caps 5 interface / 11 shared, apply-time
fail-close, schema `MaxLength`/`MaxLengthWhen`. New **intent-snapshot** feature
(`intent snapshot` / `snapshot-diff`, `GET .../intent/snapshot`) catches
residual/orphaned intent (NEWTRON_INTENT is drift-excluded). Demo services renamed
to the compact convention `[E]`+`IRB|BRD|RTD`+`[1|2]` (EIRB1/EIRB2/EIRB/EBRD/BRD/
IRB/RTD/ERTD1). **Cold, both platforms, all green — 2node-vs-primitive 25/25,
2node-ngdp-primitive 22/22, 2node-vs-service 7/7, 2node-ngdp-service 6/6**;
`go test ./...` + vet green. The service-suite cold runs earned their keep,
catching three bugs the primitives (different provisioning path) could not: (1) the
standalone `bind-ipvpn` topology step lacked `vrf_name` (the primitives bind at the
scenario level, already fixed); (2) the manual-IRB pre-provisioning named its VRF
`Vrf_IRB` while the shared evpn-irb service now derives `Vrf_EIRB1/2` — on main both
derived `Vrf_IRB` so they shared one VRF, and the per-service split made removing
the service reap the L3VNI transit the surviving manual bind still held → drift →
deprovision blocked (fixed: manual pre-provisioning uses the per-service VRF name);
(3) a vacuous verify-clean L3VNI-map check keyed by VRF (`VNI50400_Vrf_EIRB1`) not
by the L3VNI VLAN (`VNI50400_Vlan3998`) — corrected to the real key and re-run
non-vacuous on both platforms. **Process note:** a cold provision `config reload`
hit a one-off `orchagent SAI_API_HOSTIF` create-storm; it did **not** reproduce on
re-run and the identical reload succeeded warm (`EXIT=0`) — a transient cold-boot
race, NOT host degradation (host measured load ~2/24, 85 GB free, iowait/steal 0;
the reflex "degraded host" claim was retracted for lack of basis). Root-cause
discipline mattered twice: the config-reload-wipe and degraded-host hypotheses were
both wrong and corrected by the run timeline + host metrics before any fix landed.

**B-phase cold sweep 2026-07-16 (bridged/evpn-bridged composite, branch feat/bridged-composite)**:
made bridged/evpn-bridged services composites like the irb — `apply-service` assembles
the L2 bridge domain it delivers (VLAN + L2VNI-for-evpn + this port's access
membership) via the shared `ensureBridgeDomain` + `ensureAccessMembership` primitives,
then binds on the access port. An irb integrates routing and bridging, so it composes
the same L2 domain and adds an SVI gateway on top; a bridged service stops at the
membership. Teardown unified to one last-consumer predicate (`childlessExcept`) —
VLAN, L2VNI, SVI, VRF, membership — **no provenance flag**: per §24 the VLAN is a
shared object (reaped on last consumer) and the membership is per-interface
infrastructure (dies with the service), so operator config a service overlaps is
reaped with the service (user directive). The one exception: an irb leaves its own
VLAN/L2VNI standing (the EVPN bridge domain outlives the L3 service). Naming: the
helpers are the established `ensure*` family (not a new "compose" verb). **Cold,
both platforms, all green — 2node-vs-primitive 25/25, 2node-ngdp-primitive 22/22
(CiscoVS), 2node-vs-service 7/7, 2node-ngdp-service 6/6 (CiscoVS)**; `go test ./...`
(25 pkgs) + vet green; the composite apply+reap also proven directly on-device
(apply assembles VLAN+member+binding 6/6; remove reaps binding→member→VLAN 6/6).
Service-suite deprovisions dropped the now-redundant bridged/evpn-bridged manual
teardown (remove-service reaps it), kept the irb teardown. **Process note (RCA-047):**
the truly-cold run is `newtlab destroy <lab>` THEN `newtrun start` — `EnsureTopology`
warm-reuses a running lab, so a bare re-`start` runs on accumulated config-save state
(surfaces as "BGP peer already exists"), not a cold deploy. This host's cold VLAN_MEMBER
ASIC convergence runs ~184s, so 10-bridged's ASIC polls were raised 180s→240s (#261
precedent; polls exit early on success, warm runs unaffected). DP/editing-guidelines
audited: §24 owns the shared-vs-per-interface lifecycle principle, irb-service-redesign
§8 references it (§4 no-duplication; no code-function names in the principles doc).

**R-6 targeted sweep 2026-07-15 (irb composite restoration, branch feat/irb-per-member-policy)**:
the irb-affected suites, both platforms, after restoring `apply-service` as a
composite (it re-assembles the VLAN/L2VNI/VRF/SVI it delivers — DE-1's decoupling
was corrected) while keeping the delivery-point flip, plus the §7 fail-closed
trunk-eligibility gate (a filter/QoS-bearing irb service is refused on a VLAN with
any multi-VLAN member; rules are unqualified, delivered per-member only on
single-VLAN ports). **2node-vs-primitive 25/25, 2node-ngdp-primitive 22/22**
(composite + macvpn-sourced anycast gateway + refresh-keeps-SVI + reap-on-last-
consumer, cold, both platforms); **1node-vs-config 28/28** loopback (adds
`47-trunk-gate` — apply + join refusal + single-VLAN happy path); **2node-vs-service
7/7, 2node-ngdp-service 6/6** (topology-reconcile provision + dataplane + the
rewritten deprovision + verify-clean). `go test ./...` 25 pkgs + vet green. Two
non-code failures during the sweep, both diagnosed and dismissed: a test-only SAG
assertion key (`SAG_GLOBAL/IP` → `IPv4`; the anycast MAC lands correctly, verified
by direct device query) and the RCA-047-family `config reload` "SwSS not ready"
cold-boot race (`sonic-cfggen` on the composite config is clean; passes once SwSS
is up). The service suite caught the one real bug the unit tests + primitive suites
missed: a local irb's vni=0 macvpn made the composite write a `VXLAN_TUNNEL_MAP`
with VNI 0 (bind an L2VNI only when `VNI > 0`; regression test added). RCA-051
documents the ACL/QoS-can't-bind-to-IRB limitation this arc is built around.

**Full-sweep 2026-09-26 (post-#497)** (referenced by the per-suite records below as "the
2026-09-26 sweep"): all 13 suites sequentially on main @ post-#497,
both platforms, cold deploys for every lab-backed suite, each lab destroyed as its suites
finished. **197 scenarios — 196 passed, 0 failed, 1 by-design skip (L2c-round-trip), ~2h
of suite time.** Third consecutive all-green sweep. Per-suite: 1node-vs-config 28/28,
1node-vs-auth 36/37+1skip, 1node-vs-basic 9/9 (7m44s), 1node-vs-auth-deployed 3/3,
1node-vs-architecture 32/32 (47m37s), 2node-vs-primitive 25/25 cold (9m39s),
2node-vs-service 7/7 cold (6m59s), 2node-vs-drift 7/7 (10m15s), 2node-vs-drift-actuated
8/8 (6m58s), 2node-ngdp-primitive 22/22 cold (9m26s), simple-vrf-host 5/5,
2node-ngdp-service 6/6 cold (7m48s), 3node-ngdp-dataplane 8/8 cold (8m54s).

Validates on real devices, both platforms, the arc this sweep was run for: the **projection
partial-modify merge** and the **§25 acl/qos intent-record convergence** (#494), and the
**removal of spec-diff** (#496/#497). Zero product regressions — every failure the sweep
surfaced was a *stale suite*, and both had gone stale because something they asserted
changed after their last run:

1. **`1node-vs-basic/05-configdb-snapshot-actuated`** called `configdb snapshot` with no
   flag while asserting `.DEVICE_METADATA == null`. The CLI default was flipped at some
   point to return the entire CONFIG_DB (`--owned-only` became opt-in) and the scenario
   never caught up — its own description still claimed "the default owned-only filter".
   DEVICE_METADATA *is* in `excludedFromDrift`, so the assertion was right and the command
   had lost its flag. Fixed by adding `--owned-only` to the two owned-scope steps.
2. **`2node-vs-drift/12-teardown`** removed services from `Ethernet16` and `Ethernet4`.
   The irb-service-redesign flip (7fd5cb7) moved both irb services onto their VLAN
   interfaces — topology.json applies eirb1/eirb2 on Vlan400/Vlan401 and irb on Vlan100,
   and the member ports carry no binding. The service suite's own deprovision was updated
   at the time; this suite's teardown was missed, and its last ledger record (2026-07-07)
   predates the flip, so nothing had caught it. Fixed the four delivery points; 7/7 in
   10m15s, matching its pre-flip timing exactly.

**Lesson worth keeping: a suite that has not been run since an architectural change is
not evidence of anything.** Both stale suites passed every prior sweep and broke on a
change that never touched them — the 07-07 ledger records were the last time either ran,
and the IRB flip landed a week later. The per-suite "last validated" dates in this ledger
are the signal for which suites to distrust after an arc lands.

**Sweep bring-up recipe (learned the hard way 2026-09-26 — read before any sweep):**

1. **`--super-users` is not optional.** Bring the server up as
   `bin/newt-server --audit --auth-pam-service newtron-test --enforce-authorization
   --audit-integrity --spec-watch --super-users aldrin,ron --dev-superuser=false`
   with `PATH="$PWD/bin:$PATH"` (the `newtron-cli` steps exec `newtron` from the
   server's PATH). Omitting `--super-users` does not fail loudly — the suites run and
   report scenario failures like `403: ron lacks vlan.create on VLAN110`, which reads
   exactly like an authorization regression. `1node-vs-config` came back 2/10/16
   before the flag and 28/28 after it.
2. **Re-mint sessions after every server restart** — they are in-memory and a restart
   silently drops them (compounds with the 8h-TTL trap below).
3. **A loopback suite poisons the actuated suites on the same network.**
   `1node-vs-config` runs `--no-deploy` in topology mode and leaves *unsaved
   topology-mode intents* on that network's in-memory node actor. Every actuated
   suite on `1node-vs` afterwards dies at `boot-ssh` with
   `500: topology node has unsaved intents` — which presents as a 2-minute SSH
   timeout, not as a state problem. Fix: `bin/newtron -D switch1 -N 1node-vs intent
   reload` to discard (note the syntax — `-D` before the subcommand, and
   `--topology` is implicit, not a flag), or order the deployed suites for a network
   before its loopback suite.
4. **Do not fire a retry while a run is in flight.** newtrun correctly answers
   `409: run "<suite>" is already in flight`. Scenarios in `1node-vs-basic` take 2m+
   each, so a slow run looks like a finished one — check for the `scenarios —`
   summary line before relaunching.

5. **Check the principles label crosswalk — nothing else does.** `pkg/conformance`
   enforces the crosswalk's *mapping* (contiguity, coverage, no duplicates) but not the
   C/P/S labels, so "a universal principle and its newtron counterparts carry the same
   label" is prose, kept honest only by running this. It found one silent mismatch that
   had survived multiple reviews and a deliberate ten-row audit:

   ```sh
   python3 - <<'EOF'
   import re
   def rows(p, x):
       out = []
       for ln in open(p):
           if not ln.startswith('| '): continue
           c = [s.strip() for s in ln.split('|')]
           if len(c) < 6 or not c[1].isdigit() or c[4] not in ('C','P','S'): continue
           out.append((int(c[1]), c[2], c[4], c[6] if x and len(c) > 6 else ''))
       return out
   u = {n: l for n, nm, l, _ in rows('docs/DESIGN_PRINCIPLES.md', False)}
   bad = []
   for n, nm, l, xw in rows('docs/DESIGN_PRINCIPLES_NEWTRON.md', True):
       m = re.match(r'§(\d+)$', xw)
       if m and int(m.group(1)) in u and u[int(m.group(1))] != l:
           bad.append((n, nm, l, m.group(1), u[int(m.group(1))]))
   for n, nm, l, um, ul in bad:
       print('MISMATCH: newtron §%s %s [%s] vs universal §%s [%s]' % (n, nm, l, um, ul))
   print('label crosswalk:', 'aligned' if not bad else '%d mismatch(es)' % len(bad))
   EOF
   ```

   Expected output is the single line `label crosswalk: aligned`. A mismatch is a
   defect: the reference's label is the one `DESIGN_PRINCIPLES.md` gives the principle,
   for every reference section that maps to it (`docs/editing-guidelines.md` §46).

**Full-sweep 2026-07-10 (interface-kind Checkpoint 1)**: all 13 suites
sequentially on feat/interface-kind-scenarios @ post-#432 + the two
suite-found fixes (TableKeys entry-key contract; binding-gated QoS
teardown), standard enforced bring-up, identities cached, cold deploys for
2node-vs-primitive / 2node-ngdp-primitive / 3node-ngdp-dataplane, labs
destroyed as suites finished. **195 scenarios — 0 failures, 1 by-design
skip (L2c-round-trip), ~2h1m.** The suite set grew by 4 scenarios since
the 07-07 sweep (1node-vs-config 25→27: gate refusal pins + update-irb;
2node-vs-primitive 23→25: irb-bgp-peer + service-on-portchannel). Second
consecutive all-green sweep; validates the interface-kind gates, the
PORTCHANNEL_INTERFACE migration (incl. drift suites showing no false
drift), update-irb, and the SVI single-author guards across every suite.

**Full-sweep 2026-07-07** (referenced by the per-suite records below as "the
2026-07-07 sweep"): all 13 suites in the repository run sequentially, one at
a time, against main @ post-#424 (fresh binaries; standard enforced server
bring-up; `NEWTRON_USER=ron`; identities cached via the two login scripts;
each lab destroyed as soon as its suites finished). **190 scenarios — 0
failures, 1 by-design skip, ~2h6m total.** Zero fixes were needed anywhere —
the first all-suite sweep in the project's history to pass every suite on
the first attempt. Five suites got their first ledger record in this sweep
(1node-vs-basic, 2node-vs-drift, 2node-vs-drift-actuated, simple-vrf-host,
2node-ngdp-service).
- `evpn-bridged`: WORKS — 2node-ngdp-primitive, 3node-ngdp-dataplane (evpn-l2-irb L2 path)
- `routed`, `irb`, `bridged`: WORKS — 2node-ngdp-primitive
- `evpn-irb`: WORKS — 3node-ngdp-dataplane evpn-l2-irb (L2 + L3 inter-subnet via asymmetric IRB)
- `evpn-routed`: ABANDONED on CiscoVS/Silicon One (RCA-039, L3VNI DECAP blocked)
- `1node-vs-config`: VALIDATED — 29/29 PASS 2026-10-03 (loopback, 2s, fix/node-spec-view-per-operation, before and after its review fixes). Prior: 29/29 PASS 2026-09-29 (loopback, 2s, feat/qos-total-mapping). `48-qos-namespace` now also exercises the shared default scheduler's reaper for free: it asserts the whole `SCHEDULER` table is empty after the last unbind, and `SCHEDULER|DEFAULT` outlives any one policy, so it would survive unless reaped on the last *binding*. Prior: 29/29 PASS 2026-09-27 (loopback, 2s, fix/qos-reverse-owned-namespace). Suite is 29 scenarios now: adds `48-qos-namespace`, covering last-consumer reaping for a policy bound on two interfaces — unbinding the first clears only that port's queues and leaves the shared rows standing, unbinding the second reaps them (§24). Every other `bind-qos` site in the repo binds one policy on one port, so that property had no coverage. **Two scenario-design traps this scenario hit, both worth knowing:** (1) *Runtime spec authoring races the node's view.* The first draft created a 4-queue policy and bound it in the same run; the bind delivered **2** — through the server, the node's resolved-spec snapshot lagged the spec writes. It reproduced deterministically in suite context and not standalone, and it was testing spec propagation as much as QoS. Fixed by making `NS_TEST` a **fixture** in `networks/1node-vs/network.json`, as `2node-vs` already does with `TEST_4Q`. *Corrected 2026-10-03 (#511):* it was not lag. An earlier failed run had left a 2-queue `NS_TEST` that was deleted and re-created after the node was built, and a node kept the spec view it was built with, so the re-created policy was answered from the old one. Nodes now resolve their specs per operation, so runtime authoring no longer has this trap. (2) *A `cleanup:` failure fails an otherwise-passing scenario by design*, so teardown steps that duplicate main steps cannot live there; and `allow_failure` is **not** a Step field (invented in a draft, silently meaningless). With the policy as a fixture nothing persistent is mutated, so the scenario needs no cleanup block. Also note `newtrun start 1node-vs-config` **deploys the 1node-vs lab** even though every scenario is loopback — lifecycle mode ensures the topology regardless — so destroy it afterwards or pass `--no-deploy`. Prior: 28/28 PASS in the 2026-09-26 sweep (loopback, 2s). The suite is 28 scenarios now (the 25 below predates its growth). Prior: 25/25 PASS in the 2026-07-07 sweep (loopback, 2s). Prior: 25/25 (loopback `--no-deploy`, ~2s); re-run **2026-07-02 against main @ post-#366** (the DRY sweep #356–#366) as ron with 12 identities cached — 25/25, confirming the auth/client/URL-resolution changes cause no regression on the CLI-config path; prior re-run **2026-07-01 against main @ post-#347** (per-file zones #346 + the `node`/`zone` CLI `-x` fix #347 landed) as ron under the enforced + `--audit`-enabled server — confirms per-file zones (`zones/<zone>.json`) cause no regression; original 2026-06-20 against main @ 7560efd. Re-run green at every step of the register-network → IPVPN/VRF-collapse → global-platforms arc (#245, #251, #249, #250, #252, #253, #256, #257, #258, #259). The suite grew from the original 13 to 25 scenarios; this is the current full set. Loopback mode has no cold-deploy/ASIC-convergence exposure (no real switch), so it's the fast regression gate for spec/wire-shape changes. **Running it under enforcement (two operational notes):** (1) *Operator identity.* Submit the run with `NEWTRON_USER=<user>` (e.g. ron) to select the operator among cached sessions. The old hard "multiple cached sessions" CLI bail is gone — since #357 an ambiguous cache resolves to an *empty* Bearer, not an error — but under `--enforce-authorization` an empty Bearer 401s, so an explicit `NEWTRON_USER` is still how you pick the operator when more than one session is cached. The suite's own `newtron-cli` action needs no session cache at all: the runner forwards the run's operator (or a scenario's `as:`) Bearer to the server-side exec via `NEWTRON_BEARER` (`Runner.scenarioBearer`, steps_cli.go). (2) *Binary on PATH.* That exec resolves the `newtron` binary from newt-server's `$PATH`; symlink the fresh build on (`ln -sf "$PWD/bin/newtron" ~/go/bin/newtron` — `~/go/bin` is already on PATH, resolved fresh per call, no restart needed) or the 2 `newtron-cli` scenarios (setup-device, topology-show) fail with `exec: "newtron": … not found` while the 9 HTTP scenarios pass and 14 dependents skip → a 9/2/14 split. Failing steps stream their name + message in the live summary since #417; `--junit out.xml` still carries the full untruncated detail.
- `1node-vs-architecture`: VALIDATED — 32/32 PASS in the 2026-09-26 sweep (47m37s, on the cold-deployed 1node-vs lab). The long pole of any sweep — budget ~48m for it alone. Prior: 32/32 PASS in the 2026-07-07 sweep (49m0s, on the then-running 1node-vs lab). Prior: 32/32 (re-run 2026-05-31 against main @ ec16631 with bin/newt-server on :18080; 47m33s on the deployed 1node-vs lab)
- **#486 rung 0a (`spec-diff`) was REMOVED 2026-09-25.** The ledger entries below reference an
  `intent spec-diff` read and on-device suite checks that no longer exist. It was built from an
  external doc-reviewer's architectural suggestion with no operator demand, and on review the
  accounting did not hold: it added a public API route, a CLI command, two public types, a client
  method and ~150 lines to surface *one* symptom, while the bug **class** behind that symptom was
  actually found by extending `TestOpRoundTrip` with a filter + QoS-bearing service — ~30 lines,
  zero new surface. **The fixture extension was kept; the feature was deleted** (greenfield: delete,
  don't deprecate), consistent with this project's standing precedent of deferring speculative
  enhancements until a concrete need surfaces (resolution-provenance, saga). The bug fixes the
  episode produced (#492 ACL filter round-trip, #494 projection partial-modify merge + the §25
  acl/qos convergence) are unaffected and remain. See `docs/newtron/spec-diff-design.md` for the
  full justification and the decision record.
- `2node-vs-primitive`: VALIDATED — 25/25 PASS **cold-deploy** 2026-10-03 (9m33s, fix/node-spec-view-per-operation incl. its review fixes; also 25/25 cold 9m27s before them). Validates the per-operation spec view (#511) on devices: every operation re-resolves the node's specs before replay, `setup-device` builds a fresh node (node cache removed), and `dataplane-update-bgp-peer` reads node status through the new `rebuildNode`. Prior: 25/25 PASS **cold-deploy** 2026-09-29 (9m36s, feat/qos-total-mapping). Cold validation of **#507 increment 3**: `class → queue` and `queue → treatment` are now total over the platform's queues rather than the policy's, so the forward writes the range the reverse has cleared since #505. A port carries a `QUEUE` row per platform queue — the policy's queues on its own schedulers, the rest on a shared `SCHEDULER|DEFAULT` — and `TC_TO_QUEUE_MAP` is identity over every class. Schedulers stay policy-sized; `DSCP_TO_TC_MAP` was already total. The scenarios that matter here are `teardown-*` and `verify-clean`: the whole `SCHEDULER` table must be empty afterwards, which holds only if the reaper removed the shared default — the one piece of new lifecycle logic, and nothing else exercises it on a device. **Process note:** the first cold attempt failed 11/2/12 on `bridged` (`poll-asic-vlanmember-ready` below 2 of 3 SAI bridge ports) with a cascade into `configure-bridged-sw1-eth8` ("parents mismatch") and 12 skips. That is the RCA-047 flake, and the decisive evidence was **scenario ordering, not the re-run**: `bridged` is scenario 3 and `qos-lifecycle` is 8, so no QoS code had executed when it failed — causally impossible for the diff to be involved. Host load was 0.90, ruling out the degraded-host condition. Re-running cold gave 25/25. Reach for the ordering/causality check before spending ten minutes on a re-run. Prior: 25/25 PASS **cold-deploy** 2026-09-28 (9m31s, per-member coverage). Closes the last QoS coverage hole: the **per-member (irb) delivery path** had no device coverage on any platform, because the only service spec carrying a `qos_policy` lived in `3node-vs-newtcon` (not one of the 13 suites) and every suite `bind-qos` was the standalone op on a physical port. `EIRB` now carries `qos_policy: TEST_4Q` beside the `ingress_filter` it already had — the per-member *ACL* path was covered, only its QoS twin was not — so `80-service-lifecycle` grew 48 → **57 steps**. The assertions mirror the ACL ones: the member holds `PORT_QOS_MAP` + exactly four `QUEUE` rows while **`Vlan400` holds none** (RCA-051: QoS binds to physical ports only, so the negative half stops the positive being satisfied in the wrong place); the rows **survive a refresh** (remove+reapply, and they are derived from binding + membership, never recorded — so refresh is where they could vanish silently, and nothing checked it before); and they go with the binding on remove, whole-table so residue is visible. Safe to assert the whole `QUEUE` table because `EIRB` is the only QoS-bearing service in the network — checked, along with the blast radius: `eirb` is referenced only by this scenario in each primitive suite and by no `topology.json`, so the service suites are untouched. **Process note:** the edit was applied twice before it was right — a blanket `replace("MEMBER", port)` corrupted pre-existing `VLAN_MEMBER` keys into `VLAN_Ethernet12`, and the ngdp member is `Ethernet3` not `Ethernet12`. Anchor scenario edits on **step names**, not comment text (the comments wrap differently between the two platforms' copies), and grep for the corruption rather than trusting the substitution. Prior: 25/25 PASS **cold-deploy** 2026-09-27 (9m26s, same arc, pre-per-member). Re-run after the QoS assertions were extended, because the earlier 9m32s run predates them. `54-qos-lifecycle` went 7 → **15 steps** and `92-verify-clean` gained whole-table `QUEUE`/`SCHEDULER` emptiness — the step count is the evidence the additions execute rather than skip. **The coverage audit behind them is the reusable part:** across all 13 suites the only QoS assertions were `PORT_QOS_MAP` existence (6 places) and `DSCP_TO_TC_MAP` existence (2). `QUEUE`, `SCHEDULER`, `WRED_PROFILE` and `TC_TO_QUEUE_MAP` were asserted **nowhere**, so verify-clean passed with stranded queue rows sitting in tables nothing looked at — the residue the same branch fixes was invisible to the suites meant to catch it. Note what the additions do *not* do: with an unchanged policy, counting queues and sweeping the namespace give identical results, so they pass on main too (verified by reverting the QoS sources and re-running). They close the blind spot and guard future regressions; the defect itself is caught by `TestUnbindQoS_ClearsShrunkPolicyExtent`. **The shrink case is not coverable at suite level at all** — in loopback the projection is the only reality, so the rebuild replays the bind through the shrunken policy and a teardown deleting the shrunken count looks correct; on a device the drift guard refuses the unbind after a spec edit, so it is unreachable there too. Only the emitted delete set shows it. Prior: 25/25 PASS **cold-deploy** 2026-09-27 (9m32s, same branch, pre-extension). Cold validation of the **QoS reverse clearing the namespace it owns** instead of recomputing its extent from a spec. `UnbindQoS` and `RemoveService` were the only two reverses in the node package that consulted a spec at teardown — §20 prohibits it outright, and `replaySteps`' orphan-skip path *depends* on it ("removing it needs no spec — the reverse operation is self-sufficient from the intent record"), so for QoS that promise was false. Counting cannot work and no available source fixes it: reconstruction replays through *current* specs, so the spec, the projection, and the intent record all report what the policy says now, not what it said when bound. Recording the count was considered and rejected for that reason. Both reverse generators now take names only — a teardown cannot reach a spec even by accident, compiler-enforced — and clear `QUEUE|<port>|0..MaxQueuesPerPort-1` plus the policy's `SCHEDULER` range, on the strength of the bound every QUEUE write is already validated against. This is the idiom `DeleteBGPNeighborConfig` has shipped with all along (it clears all three address families whether or not a peer had them). Three separate answers to "which rows does this binding own?" collapse to none. Paired commit adds the **forward** gate the reverse exposed: a QoS-bearing irb service is refused where a member cannot hold QoS (a LAG is a legal VLAN member and ACL target but no QoS bind point), QoS-specific so filter-only services on a LAG still apply. Covers both directions cold: qos-lifecycle, acl-lifecycle, service-on-portchannel, service-lifecycle, all three teardowns, verify-clean. Paired with 2node-vs-service 7/7. **Process note — do not deploy a second lab while one is still running.** Two service-suite runs errored 7/7 with zero steps before this was understood: `EnsureTopology` probes `GET /newtlab/v1/labs/<lab>/status` once after `POST /deploy` returns 202, and a lab booting alongside another (six SONiC VMs at once) had not registered inside that window — `404` at 39s where the solo lab registers at ~42s. Nothing of the change ran, and nothing reported why: a pre-flight topology failure yields ERROR results with no scenario events behind them, so the CLI has no message to print, the exit code stays 0 (`hasError` is set only from scenario-end events), and no `level=error` line is logged either. That path dates to 2026-05-28 and is only reachable when topology-ensure fails — the diagnosis came from the server's request log, not from newtrun. Destroy each lab as its suites finish, as the sweep recipe says. Prior: 25/25 PASS **cold-deploy** in the 2026-09-26 sweep (9m39s). Prior: 25/25 PASS **cold-deploy** 2026-09-24 (9m33s, fix/projection-partial-modify-merge @ #494). Cold validation of the **§25 two-writer convergence** — the root fix the two entries below only worked around. `acl|<name>` and `interface|<name>|qos` each had two writers *and* two deleters (the standalone ops vs the ApplyService/RemoveService composite, hand-writing the same records); they diverged on `filter` (#492) and the projection-level twin of the class was #494, both fixed by aligning a copy. Now there is one owner per record — `createACLIntent`/`deleteACLIntent` (acl_ops.go) and `createQoSBindingIntent`/`deleteQoSBindingIntent` (qos_ops.go), forward and reverse named and shipped together (§15), with `aclKey`/`aclRuleKey`/`qosBindingKey` following the existing `bindingKey` idiom. Every caller routes through them; the only `writeIntent`/`deleteIntent` for these records now live inside the owners. **The direction matters and the obvious one was wrong:** `op()`'s own doc directs composites like ApplyService to manage their own ChangeSet, so routing ApplyService *through CreateACL* would have forced a composite into the simple-CRUD helper and required a caller-specific escape hatch — the owner is the intent **record**, not the operation. Deliberately left un-converged because they are decisions, not copies: each caller's ChangeSet lifecycle, and its idempotency behaviour (CreateACL returns an empty set when the record exists; ApplyService merges the new port into the shared ACL). The irb path still records no bind-qos intent (unreplayable — would abort the next rebuild), expressed by *not calling* the owner, never a flag on it. Covers both directions cold: acl-lifecycle + qos-lifecycle (standalone owners), dataplane-update-acl-rule (`aclRuleKey`), service-on-portchannel, service-lifecycle (service-derived ACL + spec-diff), teardown-* + verify-clean (reverse owners). Paired with 2node-vs-service 7/7 for the deprovision path. Prior: 25/25 PASS **cold-deploy** 2026-09-22 (9m25s, fix/projection-partial-modify-merge @ #494). Cold validation of the **projection partial-modify fix** — the class behind the #492 ACL-filter symptom. Extending `TestOpRoundTrip` to apply a **filter + QoS-bearing service** (it only ever applied a bare `routed` service) caught it: `render()`'s add/modify case commented *"HSET merge"* but the code **full-replaced** the typed projection struct via the hydrator, so any **partial `cs.Update`** to a full-replace (typed) hydrator table dropped every field it omitted — `updateAclPorts` writing `{ports}` wiped `type/stage/policy_desc` off a service ACL in the projection, diverging from the device (where the real HSET merges, §48) and would show false drift after any rebuild. Class = partial `cs.Update` to a typed hydrator table: **ACL_TABLE** (`updateAclPorts`, `bindAclConfig`) + **BGP_PEER_GROUP_AF**; `mergeHydrator` tables (DEVICE_METADATA, …) already merged (the design's mechanism for partial-update tables) — it is **not** "all `Create*`". Fixed once at the projection layer: `render` merges a `ChangeModify` over the row's existing fields before hydrating, mirroring the device HSET. Delivery untouched (`cs.Apply` still HSETs only changed fields; teardown-replace `ChangeReplace` still full-replaces → §48 split preserved); rebuild budget preserved (merge source is the existing `prior` snapshot, taken during reconstruction only when a modify is present via `cs.hasModify` — 88ms @ 1000 intents, unchanged). This **subsumes** the #492 two-writer note below: the ACL/QoS service-object paths now round-trip losslessly and the extended fixture guards the class. Cold clean incl. dataplane-update-acl-rule, service-on-portchannel, service-lifecycle (spec-diff steps), verify-clean; `bridged` clean (host healthy); `go test ./...` (25 pkgs) + vet green. Prior: 25/25 PASS **cold-deploy** 2026-09-22 (8m56s, main @ post-#492, first cold run with the `spec-diff` on-device check in service-lifecycle, #486 rung 0a). **The cold run earned its keep — it found a bug the unit tests structurally could not.** The added `spec-diff-up-to-date` check asserts `intent spec-diff` returns empty on a freshly-provisioned device (device applied intent == what current specs would apply). The FIRST run FAILED it: spec-diff reported a spurious `filter: FILTER_IRB → ""` on the service-created ACL. Root cause (fixed #492): the `acl|<name>` intent has **two writers** — apply-service hand-writes it with the `filter` provenance (§24/§25), while the create-acl *replay* goes through `CreateACL`, which dropped `filter`. `TestOpRoundTrip` missed it (fixture uses standalone ACLs, no filter — a coverage gap). Fixed by recording+replaying `filter` through `CreateACL`; regression test verified to fail without the fix. On-device detection also proven: a real `network.json` edit → watcher reload → spec-diff reported the moved params (`interface|Vlan400|service` l2vni 50400→50888, `macvpn|400` vni), restored to empty on revert. **Note (closed 2026-09-24):** the two-writer §25 duplication this fix only *aligned* is now removed — one owner per intent record, every caller routed through it (see the 09-24 entry above). Two corrections to what this note originally claimed: the root fix is **not** "converge apply-service onto CreateACL" (`op()` directs composites to own their ChangeSet, so the owner is the intent *record*, not the operation), and the duplication was never just apply-service-vs-CreateACL — it was four twins, create **and** delete, across ACL **and** QoS (§15 makes the reverse half mandatory, not optional). Prior: 25/25 PASS **cold-deploy** 2026-07-31 (9m41s, main @ post-#470, first cold run since the 07-19 VRF sweep and the first with the **spec watcher on by default** (#468/#470). Twelve PRs had merged unvalidated, three of them runtime-affecting: typed 400s for required-parameter and topology-link validation (#465), newtlab 404-not-500 for an absent lab/node (#463), and the default-on watcher. The watcher was the one needing device-level proof — newtrun provisions via topology-reconcile, which writes specs continuously while SSH sessions are live, and a spurious reload drains node actors. Clean: no reload churn, no dropped sessions. **Process note:** getting to the start line surfaced a teardown bug (fixed #471) — `newtlab destroy` reported success while leaving 3 VMs running and holding ports, because the CLI builds a bare `&Lab{NetworkID:…}` with no StateDir and the sweep scoped to `""`. Verify `ps -eo comm | grep qemu` is empty after a destroy before trusting a "cold" run; a redeploy over orphans collides on SSH ports. Prior: 25/25 PASS **cold-deploy** 2026-07-17 (9m34s, feat/status-kind-aware-legs — the A4 kind-aware `/status` LAG/SVI legs + the portchannel member-storage fix, PR #441). Getting to green was an RCA-047 masterclass in *not* blaming the diff. The `bridged` ASIC poll (`poll-asic-vlanmember-ready ≥ 2`) flaked hard — orchagent stalling at **1 of 3** SAI bridge ports, idle (0% CPU, no retry storm, no SAI error), with CONFIG_DB fully correct — at a **high** rate on a host degraded by this session's many cold deploy/destroy cycles (there every branch *and* main failed), which a **host reboot** dropped to intermittent. A degraded-host `main` run failing briefly implicated a pre-existing regression; a full **bisect** corrected that: cold-green at 4c10537 (#439) with a **byte-identical emitted CONFIG_DB** (VLAN/VLAN_MEMBER/PORT) to HEAD, cold-green at 796dbb4 (origin/main) and at 15f439d (portchannel commit), while HEAD flaked once then passed the full 25/25 on rerun. Proof the A4 read-surface can't reach the bridged write path: `VLANMembers` is read only by `/status`+`/interfaces`; the `configure-interface` write path uses the unchanged `vlanMemberPorts`. **Lesson:** on this VS host `bridged` is intermittently flaky (RCA-047 cold SAI convergence at exactly-1/3 bridge ports); confirm reproducibility (re-run) before attributing a failure to a diff, and never trust a degraded-host A/B — reboot first. Prior: 25/25 PASS **cold-deploy** 2026-07-14 (9m50s, feat/irb-service-redesign @ Phase C — the service-binding intent re-key to interface|<name>|service; apply/remove lifecycle produces clean state cold, confirming the DAG re-parenting + childless-identity teardown). Prior: 25/25 PASS **cold-deploy** 2026-07-10 (9m48s, feat/interface-kind-scenarios @ post-#432 + the TableKeys and QoS-teardown fixes). Suite grew to 25: 57-irb-bgp-peer (BGP Established ON Vlan200 over a bridged E16 domain + the update-irb in-place gateway-move device leg) and 59-service-on-portchannel (TRANSIT service applied ON PortChannel2 → service L3 in PORTCHANNEL_INTERFACE, session over the LAG, clean teardown); 56-portchannel gained canonical-LAG-table assertions (PORTCHANNEL_INTERFACE rows, zero INTERFACE|PortChannel residue) + acl-on-lag. The iteration to green surfaced and fixed two product bugs: ConfigDBClient.TableKeys returned transport-state-dependent key forms (prefixed when connected, entry keys from the projection fallback — now always entry keys per the documented contract), and RemoveService emitted an unconditional PORT_QOS_MAP delete that the narrowed LAG schema correctly refused (now binding-gated per §15). One cold run also hit the RCA-047-family orchagent starvation under 16-VM host load (first-boot factory-cleanup RIF-removal retry loop starves the vlan-member consumer; 46k retry lines) — did NOT reproduce on rerun; flake, evidence preserved in session scratchpad. Prior: 23/23 PASS **cold-deploy** in the 2026-07-07 sweep (9m10s). Prior: 23/23 cold (9m1s, 2026-07-06 against main @ post-#417, suite now 23 scenarios: the §48 dataplane continuity checks landed — 34-dataplane-update-bgp-peer (monotonic-uptime witness) and 36-dataplane-update-acl-rule (zero-loss drop-budget soak with a DROP backstop) — plus the #417 runner-edge adoptions live in the suite (cleanup: blocks, host-exec poll, device-scoped capture). Ran green cold 4× during the #415–#418 arc. The static-route and evpn-peer continuity checks do NOT live here: runtime STATIC_ROUTE creation needs the RCA-044 restart-replay and a second mid-suite bgp restart crash-loops bgp.service (static check → 2node-ngdp-primitive); the evpn witness is withdrawn entirely (RCA-049 addendum). Prior record: 21/21 PASS cold (7m26s, 2026-06-20 against main @ post-#261, Force10-S6000_vs, host shared with 3 labs / 19 VMs). First cold-deploy validation recorded against the global-platforms layout (#257 renamed the platform `sonic-vs` → `Force10-S6000_vs`; nodes updated). This run surfaced and fixed RCA-047: under heavy host contention a cold orchagent's SAI throughput slips past the `bridged` scenario's 60s ASIC poll; the fix (#261) raised that poll's budget to 180s (polls exit early on success, so warm runs are unaffected). **Process note (§42):** validate cold — `newtrun start` deploys the topology itself (lifecycle mode), so a warm re-run on an already-deployed lab masks the cold ASIC race and returns a false pass. Previously validated 21/21 on 2026-06-09 (5m47s, lighter host → the 60s budget held) against `feat/network-id-from-suite-topology` for #116. Validates the per-suite/per-lab network ID change: `newtlab deploy 2node-vs` registers newtron network as `id="2node-vs"` (not `"default"`); `newtrun start 2node-vs-primitive` derives `NetworkID="2node-vs"` from `suite.Network`; both reach the same registered slot end-to-end. Also surfaced a layering issue not captured in the original #116 design — newtlab-server held a single fixed-id newtron client at startup, so it couldn't serve per-lab IDs; fixed by changing `Config.NewtronClient` to `Config.NewtronClientFor func(networkID) SpecClient`, plus a fallback in `cmd/newtlab/main.go` `resolveTarget` for already-deployed labs whose `state.Dir` was empty. Previously validated 21/21 on 2026-06-07 against main @ 9139fd7 (post-#112 URL pluralization).
- `2node-vs-service`: VALIDATED — 7/7 PASS **cold-deploy** 2026-10-03 (7m1s, fix/node-spec-view-per-operation) — the topology-reconcile path writes specs while device sessions are live, the case the per-operation spec view most affects. Prior: 7/7 PASS **cold-deploy** 2026-09-27 (6m54s, fix/qos-reverse-owned-namespace, deployed alone after the primitive lab was destroyed). The designated test for the **reverse** half: `deprovision` + `verify-clean` drive `RemoveService`'s QoS teardown, and the provision leg goes through `topology-reconcile` rather than the primitives' scenario-level ops — the path the ledger records as catching teardown bugs the primitives structurally cannot. Prior: 7/7 PASS **cold-deploy** in the 2026-09-26 sweep (6m59s). Prior: 7/7 PASS 2026-09-24 (6m56s, fix/projection-partial-modify-merge @ #494, warm on the config-clean lab the primitive suite had just verified). Ran as the designated test for the **reverse** half of the §25 convergence: `deprovision` + `verify-clean` exercise RemoveService's `deleteACLIntent`/`deleteQoSBindingIntent`, and the provision leg goes through `topology-reconcile` rather than the primitives' scenario-level ops — the path the ledger records as catching teardown bugs the primitives structurally cannot. Prior: 7/7 PASS **cold-deploy** 2026-07-31 (7m1s, main @ post-#470). The strongest test of the default-on spec watcher (#468/#470): this suite provisions via `topology-reconcile`, which writes specs continuously while SSH sessions are live — exactly the interaction a spurious reload would break by draining node actors. Clean. Prior: 7/7 PASS **cold-deploy** 2026-07-19 (7m9s, fix/vrf-interface-mode-ipvpn-membership; first cold validation of this suite — prior records were warm). The provision path is `topology-reconcile` (unlike the primitives' scenario-level ops), so it exercised the standalone `bind-ipvpn` topology step (needed the `vrf_name` add) and the manual-IRB pre-provisioning (needed the per-service VRF-name fix — see the sweep note above); deprovision + verify-clean (with the corrected non-vacuous L3VNI-map check + the per-device VRF snapshot) all green. Prior: 7/7 PASS in the 2026-07-07 sweep (7m3s, fresh 2node-vs-service deployment, shared by the two drift suites below). Prior: 7/7 twice consecutively (run 1: 2026-06-07 21:33, 4m50s; run 2 confirmation: 2026-06-08 19:22, 4m41s; both against main @ ffe03eb + scenario fixes in this commit, bin/newt-server :18080). The other six scenarios (boot-ssh, provision, verify-health, dataplane, deprovision, verify-clean) have been validated many times and were not affected by the URL pluralization (#113). The 7th scenario, rollout-admin-status, was added 2026-06-04 in PR #74 as a demonstration of the parameterized-scenario feature and never validated end-to-end against the dependency chain; the post-pluralization run surfaced two gaps in its design: (1) no `requires:` field, so the topo-sort ran it before `provision` (writeIntent: parent "device" does not exist); (2) no reverse step for the admin_status property it sets (deprovision: deleteIntent has children — §15 violation). Both fixed in this commit. The CLAUDE.md "6/6 PASS, 2026-05-31" measurement predates the 7th scenario's addition by four days; this twice-confirmed 7/7 is the first record of the 7-scenario suite running clean end-to-end.
- `2node-ngdp-primitive`: VALIDATED — 22/22 PASS **cold-deploy** 2026-09-29 (9m19s, CiscoVS, feat/qos-total-mapping). Same total-mapping change as the vs side; `qos-lifecycle` 15 steps, `service-lifecycle` 57, `verify-clean` 54. Prior: 22/22 PASS **cold-deploy** 2026-09-28 (9m33s, CiscoVS, per-member coverage). Same per-member QoS coverage as the vs side, on `Ethernet3` (this platform's VLAN 400 member — **not** Ethernet12; the port names are not symmetric between the two networks). `service-lifecycle` 57 steps. Prior: 22/22 PASS **cold-deploy** 2026-09-27 (9m13s, CiscoVS, same arc, pre-per-member). Ran because this suite's `54-qos-lifecycle` and `92-verify-clean` carry the same extended QoS assertions as the vs side — symmetric edits are not evidence, per this ledger's own lesson. `qos-lifecycle` 15 steps, `verify-clean` 52 → 54. Prior: 22/22 PASS **cold-deploy** in the 2026-09-26 sweep (9m26s, CiscoVS). Prior: 22/22 PASS **cold-deploy** 2026-07-31 (10m10s, main @ post-#470, the CiscoVS half of the same sweep as the 2node-vs-primitive entry above — twelve PRs merged since 07-19, three runtime-affecting, the spec watcher now on by default). Silicon One exercises what the VS platform cannot: unified frrcfgd and the canonical-LAG assertions (PORTCHANNEL_INTERFACE rows, zero INTERFACE|PortChannel residue). Ran green **while a second lab (newtcon's 2node-vs) was provisioning concurrently** — the RCA-047 contention scenario that has historically flaked `bridged` cold ASIC convergence — so no contention question to answer this time. Prior: 22/22 PASS **cold-deploy** 2026-07-10 (9m59s, feat/interface-kind-scenarios; first try). 56-portchannel gained the canonical-LAG-table assertions (PORTCHANNEL_INTERFACE rows + zero INTERFACE|PortChannel residue — proving Silicon One intfmgrd programs from the yang-canonical table) and acl-on-lag (ACL_TABLE ports carries the LAG). Prior: 22/22 PASS **cold-deploy** in the 2026-07-07 sweep (9m53s). Prior: 22/22 cold (9m20s, 2026-07-06 against main @ post-#417, CiscoVS cisco-p200). Suite gained 35-dataplane-update-static-route (§48 zero-loss drop-budget soak; lives here because split of platform duties is empirical — see the 2node-vs entry) with the #417 cleanup:/poll adoptions. Ran green cold 3× during the #415–#418 arc. Note: these CiscoVS nodes run **unified frrcfgd** (`docker_routing_config_mode: unified` in the topology), not split bgpcfgd — RCA-044's split-mode framing does not describe this repo's fabrics (verified during RCA-049).
- `3node-ngdp-dataplane`: VALIDATED — 8/8 PASS **cold-deploy** in the 2026-09-26 sweep (8m54s). Prior: 8/8 PASS **cold-deploy** in the 2026-07-07 sweep (8m54s). Prior: 8/8 cold (9m4s, 2026-07-06 against main @ post-#418, with the RCA-049 fixes live: canonical-struct decode in the update handlers + the BGPNeighborExists projection leg). This fabric's overlay is **leaf1↔leaf2 by design** (nodes/leaf{1,2}.json `evpn.peers`; the spine is underlay-only transit with NO VTEP/loopback overlay) — do not author tests that add/remove overlay peers here; every loopback pair is profile-owned and AddBGPEVPNPeer now refuses adoption (§27).
- `1node-vs-basic`: VALIDATED — 9/9 PASS **cold-deploy** 2026-10-03 (9m52s, fix/node-spec-view-per-operation) — `07-service-projection-actuated` covers the service projection now rebuilding each cached node first. Prior: 9/9 PASS in the 2026-09-26 sweep (7m44s, cold-deployed 1node-vs lab) — **after fixing a stale scenario the sweep caught.** `05-configdb-snapshot-actuated` ran `configdb snapshot` with no flag while asserting `.DEVICE_METADATA == null`; the CLI default had flipped to return the entire CONFIG_DB (`--owned-only` is opt-in now) and the scenario never caught up — its own description still called owned-only "the default". DEVICE_METADATA *is* in `excludedFromDrift`, so the assertion was right and the command had lost its flag. Fixed by adding `--owned-only` to the two owned-scope steps. Also note this suite's scenarios are slow (perwrite/service-projection/projection-diff are ~2m20s each) — a run in progress looks stalled; check for the summary line before assuming it finished. Prior: 9/9 PASS (7m41s, 2026-07-07 sweep, on the running 1node-vs lab). First ledger record for this suite.
- `2node-vs-drift`: VALIDATED — 7/7 PASS in the 2026-09-26 sweep (10m15s, warm on the cold 2node-vs-service deployment) — **after fixing a stale teardown the sweep caught.** `12-teardown` removed services from `Ethernet16` and `Ethernet4`, but the irb-service-redesign flip (7fd5cb7) moved both irb services onto their VLAN interfaces: topology.json applies eirb1/eirb2 on Vlan400/Vlan401 and irb on Vlan100, and the member ports carry no binding (`500: interface Ethernet16 has no service to remove`). The service suite's own deprovision was updated at the time; this teardown was missed, and the 07-07 record below **predates the flip by a week**, so no sweep had run it since. Fixed the four delivery points; the 10m15s matches its pre-flip timing exactly. Prior: 7/7 PASS (10m15s, 2026-07-07 sweep, warm on the 2node-vs-service deployment; the reprovision scenario dominates at 4m40s). First ledger record.
- `2node-vs-drift-actuated`: VALIDATED — 8/8 PASS in the 2026-09-26 sweep (6m58s, same deployment). Prior: 8/8 PASS (5m36s, 2026-07-07 sweep, same deployment). First ledger record.
- `simple-vrf-host`: VALIDATED — 5/5 PASS in the 2026-09-26 sweep (7s, warm on the 2node-ngdp lab straight after the primitive suite). Prior: 5/5 PASS (7s, 2026-07-07 sweep, warm on the 2node-ngdp lab straight after the primitive suite). First ledger record.
- `2node-ngdp-service`: VALIDATED — 6/6 PASS **cold-deploy** in the 2026-09-26 sweep (7m48s, CiscoVS). Prior: 6/6 PASS **cold-deploy** 2026-07-31 (7m59s, main @ post-#470; CiscoVS half of the same service-suite pair). **Session-TTL trap — read this before a sweep:** the first attempt reported 3 failures that were NOT a regression. A session key lives 8h and dies mid-run without warning: scenarios 1–2 passed, then everything after 22:05:25 returned `401: invalid or expired session key`, and a host step failed with `SSH session: EOF` as collateral against the half-verified device. The tell that it was environmental: 2node-vs-service passed 7/7 on identical code seven minutes earlier. Re-minting the session and re-running cold gave 6/6. **Mint a fresh session immediately before a sweep** rather than reusing whatever is cached — an already-old session survives the first suite and dies in the tail, where it looks like a platform-specific failure. (A server restart also drops in-memory sessions.) Prior: 6/6 PASS **cold-deploy** 2026-07-19 (7m59s, fix/vrf-interface-mode-ipvpn-membership; first cold validation on CiscoVS — same topology fixes as the vs-service suite: standalone `bind-ipvpn` vrf_name + manual-IRB per-service VRF name + corrected non-vacuous L3VNI-map check). Prior: 6/6 PASS (7m57s, 2026-07-07 sweep, fresh 2node-ngdp-service deployment, warm). First CLAUDE.md ledger record (previously noted only as "6/6, Feb 2026" in session memory).
- `1node-vs-auth`: VALIDATED — 36/37 PASS / 0 FAIL / 1 SKIP (by design) 2026-10-03 (loopback, fix/node-spec-view-per-operation, before and after its review fixes). Prior: 36/37 PASS / 0 FAIL / 1 SKIP (L2c-round-trip, by design) in the 2026-09-26 sweep (<1s, loopback). Prior: 36/37 PASS / 0 FAIL / 1 SKIP (L2c-round-trip by design) in the 2026-07-07 sweep (<1s; the suite grew by one scenario since the 36-scenario records below). Prior: 35/36; re-run **2026-07-01 against main @ post-#348** (per-file zones #346 + node/zone CLI `-x` #347) — confirms per-file zones (`zones/<zone>.json`) cause no regression on the full L0→L6 auth arc; ran twice consistently, seconds each (loopback), under the running `--enforce-authorization --auth-pam-service newtron-test --audit --audit-integrity --spec-watch` server (extra global `--super-users aldrin,ron --dev-superuser=false` is harmless — `root` is super via the network's own `super_users:[root]`). Needs `newtron` on the server's PATH for the L6 `newtron-cli` audit-verify exec (`ln -sf "$PWD/bin/newtron" ~/go/bin/newtron`; see the config-suite caveat above). Original 2026-06-20 against main @ post-#255, `bin/newt-server --networks-base ... --platforms-base ... --audit --auth-pam-service newtron-test --enforce-authorization --audit-integrity --spec-watch`, completes in seconds (loopback). This run validated the IPVPN/VRF-name collapse follow-up (#255): the suite's 75-L4-vrf-permission-families scenarios were updated to the single-name bind-ipvpn wire shape (IPVPN name IS the SONiC VRF name, `^Vrf[A-Za-z0-9_]*$`), and a stale `/profiles` → `/nodes` route in 00-L0-secret-store-resolves (which had been 404-ing and skipping the whole dep chain) was fixed in the same PR. Requires `--audit` set for the L4-audit-read-gated scenarios; without it they 404. (Flag renamed from `--audit-log PATH` in #341 — audit is per-network now, no path.) Prior baseline: 32/33 on 2026-06-16 against main @ post-#192. **First end-to-end validation of this suite in the project's history** — the suite was authored in PR #139 (May 2026) but the actual run that PR #182 forced surfaced multiple pre-existing bugs (canonical-form where-patterns + the `bin/newtrun start` Bearer-forwarding gap closed in PR #186) plus added 5 new scenarios via PR #181 + 3 via PR #188. The 33 scenarios cover the full L0→L6 arc plus the new L4-vrf-families (vrf.bind/vrf.route/bgp.peer), L5-service-dimension (where:{service:"X"} on gateService-routed permissions), and L4-auth-read-gated (engage-when-configured `auth.read` permission). Reproducible via the 3-command operator-friendly recipe in `networks/1node-vs-auth/suites/1node-vs-auth/README.md` §Validation.
- `1node-vs-auth-deployed`: VALIDATED — 3/3 PASS in the 2026-09-26 sweep (<1s, on the cold-deployed 1node-vs lab). Prior: 3/3 PASS in the 2026-07-07 sweep (<1s, on the running 1node-vs lab). Prior: 3/3, re-run **2026-06-30 against main @ post-#343** (the per-network audit arc #340–#343 landed) with `bin/newt-server --enforce-authorization --auth-pam-service newtron-test --audit --audit-integrity --super-users aldrin,ron --dev-superuser=false --spec-watch`, <1s on the already-deployed 1node-vs lab; first validated 3/3 on post-#336 (#337). Added in #337 as the **actuated** counterpart to `1node-vs-auth`: where that suite is loopback (`--no-deploy`, every scenario `?mode=topology` so the gate fires before any transport) and therefore never crosses the newtron→newtlab boundary, this one runs WITHOUT `--no-deploy` so device ops force SSH-port resolution from newtlab over HTTP loopback under PAM — the exact cross-engine path #335's internal service token fixed, previously guarded by nothing. Three scenarios: `00-cross-engine-ssh` (as ron, actuated `ssh-command echo ok` round-trips → internal newtlab lookup authenticated; a regressed service token surfaces as `newtlab (401)`), `10-cross-engine-health` (as ron, actuated `GET /health` connects + returns `oper_checks`), `20-enforcement-live` (as mallory/ungranted, actuated write DENIED → enforcement live, so 00/10 aren't vacuous). Non-mutating on the device (00/10 read; 20 denied pre-transport) and `EnsureTopology` reuses a running lab, so it's safe against an already-provisioned switch1 and doesn't need a cold deploy. Cache identities first: `sh networks/1node-vs/suites/1node-vs-auth-deployed/login-users.sh`; run `NEWTRON_USER=ron bin/newtrun start 1node-vs-auth-deployed`. Recipe in that suite's README.md §Validation. **Post-#343 the run also confirms per-network audit end-to-end on the actuated path:** the 4 events (ron ALLOW `ssh-command` + `authcheck:device.write`; mallory DENY `create-vlan` + `authcheck:vlan.create`) all land in `networks/1node-vs/audit/audit.log` with `network=1node-vs`, and `bin/newtron -N 1node-vs audit verify` reports the hash chain clean (4 entries) — proving both mutation and decision events route to the network's own log, not just under loopback. (Cross-engine calls in newt-server are HTTP loopback, not in-process Go calls — the #335 401 is the proof; #337 also corrected the auth-design.md/newt-server.md passages that still claimed in-process.)

## Feature Implementation Protocol (SONiC CONFIG_DB)

*Principle: `DESIGN_PRINCIPLES.md` §37. In newtron: `DESIGN_PRINCIPLES_NEWTRON.md` §38.*

Before writing CONFIG_DB entries for a SONiC feature: (1) find the SONiC CLI path and
read its source, (2) configure via CLI on a real device and capture CONFIG_DB ground
truth, (3) read the daemon source for processing order, (4) implement the same entries
in the same order, (5) create a targeted newtrun suite before composite integration.
**Never assume a CONFIG_DB path works without CLI verification on a real device.**

## Model Escalation

*Rule: `docs/ai-instructions.md` §17.* If a mechanical subagent returns without a
result, or makes no progress for 15 minutes, the session that dispatched it takes
the work back and does it on the lead model. A build or test suite that is still
advancing is progress, however long it runs. A subagent that returns because it
reached a stop or a question has not failed.

## Testing Protocol

*Principle: `DESIGN_PRINCIPLES.md` §40. In newtron: `DESIGN_PRINCIPLES_NEWTRON.md` §42.*

Always start on a freshly deployed topology. Polling checks must not pass vacuously
(zero items = keep polling). Test timeouts must account for CONFIG_DB entry count.

## Documentation Freshness Protocol

When updating docs after schema/API changes (renamed fields, new types, changed CLI flags):

1. **Don't rely on targeted grep alone.** Grepping for known stale patterns (`"l3_vni"`,
   `--import-rt`) gives false confidence — it misses prose descriptions, glossary tables,
   Go code examples, incomplete flag lists, and contradictory statements.

2. **After the initial fix pass, dispatch a full-file audit agent** that reads the entire
   document end-to-end and checks every reference against the ground truth schema. Provide
   the complete ground truth (all field names, all CLI flags, all type values) so the agent
   can catch staleness in any form — not just the patterns you already know are wrong.

**CLAUDE.md freshness**: After updating an architecture doc, verify that the CLAUDE.md
sections summarizing the updated content still match. CLAUDE.md is a derivative (see
meta-instruction at top of file). An architecture doc revision that adds mechanisms,
renames concepts, or changes the pipeline model makes CLAUDE.md stale unless both are
updated together. This is a step in the architecture update workflow — not a deferred
TODO. See `docs/ai-instructions.md` §20.

3. **Fix everything the audit finds before committing.** One commit, fully clean.

## User Preferences

- Never compact away the last 5 prompts and responses during context compression.
- When agents are running, include a status line in each response showing count, model (fable/opus), and status. Example: **Agents: 2 running** (1 fable, 1 opus) / 3 completed. Omit when no agents are active.
