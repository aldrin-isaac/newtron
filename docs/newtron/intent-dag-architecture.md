# Intent DAG Architecture

## 1. Purpose

Every NEWTRON_INTENT record participates in a directed acyclic graph (DAG)
that encodes structural dependencies between configuration resources. The DAG
answers three questions:

1. **Can I create this resource?** — All parents must exist.
2. **Can I delete this resource?** — All children must be gone.
3. **Does anything depend on this resource?** — Read `_children`.

The DAG replaced:
- `DependencyChecker` CONFIG_DB scanning for reference counting
- `stepPriority` map for reconstruction ordering
- Dual-tracking CSV fields (`members`, `vni`) on parent intents (see §7 for
  fields retained for self-sufficient teardown)
- Manual precondition checks that verify prerequisite resources exist

## 2. Intent Record Structure

Every NEWTRON_INTENT record stores domain parameters alongside two DAG
metadata fields:

```
NEWTRON_INTENT|interface|Ethernet0 → {
    operation:  "interface-init"
    state:      "actuated"
    _parents:   "device"                                     ← DAG: the port's identity
    _children:  "interface|Ethernet0|mtu,interface|Ethernet0|vlan|100"  ← DAG: what is on it
}

NEWTRON_INTENT|interface|Ethernet0|vlan|100 → {
    operation:  "configure-interface"
    state:      "actuated"
    vlan_id:    "100"
    tagged:     "false"
    _parents:   "interface|Ethernet0,vlan|100"               ← DAG: Ethernet0 is a member of VLAN 100
    _children:  ""
}
```

| Field | Type | Lifecycle | Writer |
|-------|------|-----------|--------|
| `_parents` | CSV of resource keys | Set at creation, immutable, cleared at deletion | `writeIntent` of this record |
| `_children` | CSV of resource keys | Empty at creation, grows/shrinks as children register/deregister | `writeIntent`/`deleteIntent` of child records |

The `_parents` and `_children` fields are stored as regular fields in the
NEWTRON_INTENT Redis hash. The underscore prefix distinguishes them from
domain parameters. `NewIntent` strips them from `Params` into dedicated
fields; `ToFields` serializes them back.

`_parents` and `_children` are added to `intentIdentityFields` so they are
excluded from the `Params` map — they are DAG metadata, not domain parameters.

### 2.1 Kind-Prefixed Resource Keys

Every intent resource key follows the pattern `kind|identity`:

```
device                              kind=device  identity=(singleton)
vlan|100                            kind=vlan    identity=100
vrf|CUSTOMER                        kind=vrf     identity=CUSTOMER
acl|EDGE_IN                         kind=acl     identity=EDGE_IN
interface|Ethernet0                 kind=interface  identity=Ethernet0
interface|Ethernet0|qos             kind=interface  identity=Ethernet0|qos
macvpn|100                          kind=macvpn  identity=100
route|CUSTOMER|10.0.0.0/8           kind=route   identity=CUSTOMER|10.0.0.0/8
```

The kind is always the first segment (before the first `|`). Splitting on the
first pipe extracts it uniformly. The `device` singleton has no pipe —
`strings.SplitN("device", "|", 2)` returns a single-element slice `["device"]`.
Code that extracts kind must handle this: if the split produces one element,
the kind is the entire key and the identity is empty (singleton).

**Why this matters.** NEWTRON_INTENT is a single flat Redis hash namespace — all
resource types share one table. Unlike CONFIG_DB, where the table name itself
carries the type (`ACL_TABLE`, `VLAN`, `VRF`), intent keys have no table-level
discriminator. The kind prefix **is** the type discriminator. Without it, code
that processes intent keys needs external knowledge or special-case logic to
determine what a key represents.

The kind prefix enables:

- **Uniform parseability.** `strings.SplitN(key, "|", 2)` extracts `[kind, rest]`
  for every key in the table. No regex, no interface-name detection heuristics.
- **Kind-based filtering.** `newtron intent tree switch1 vlan` finds all keys
  where kind=`vlan`. `newtron intent tree switch1 interface` finds all
  interface-scoped intents. The §12 CLI feature depends on this.
- **Self-describing keys.** Reading `interface|Ethernet0|qos` tells you what it
  is. Reading `Ethernet0|qos` requires you to know that `Ethernet0` is an
  interface name and not a kind prefix.
- **No special cases.** Without the prefix, interface keys are the sole exception
  to the `kind|identity` convention. Every piece of code that parses intent keys
  — tree walk, health checks, reconstruction, orphan detection — would need an
  `else if looksLikeInterfaceName(key)` branch. One exception invites more.
- **Consistent with the Unified Naming Convention** (CLAUDE.md §31). The CONFIG_DB
  convention says "the table name carries the object kind" so keys don't repeat
  it. NEWTRON_INTENT has one table for all kinds — therefore the key must carry
  the kind.

## 3. Invariants

These invariants hold at all times. Violation indicates a code bug.

**I1 — Acyclicity.** The parent graph contains no cycles.

**I2 — Bidirectional consistency.** If child C lists parent P in `C._parents`,
then P lists C in `P._children`. Conversely, if P lists C in `P._children`,
then C lists P in `C._parents`.

**I3 — Referential integrity.** Every resource key in `_parents` and
`_children` points to an existing intent record.

**I4 — Parent existence on creation.** `writeIntent` for a child fails if any
declared parent does not have an existing intent record.

**I5 — Child absence on deletion.** `deleteIntent` for a parent fails if
`_children` is non-empty.

**I6 — Child-only relationship writes.** Only a child's `writeIntent` or
`deleteIntent` modifies the `_children` field of a parent. No other code
path writes to `_children`. Parents never modify their own `_children`.

**I7 — Parent immutability (of children).** A parent never writes, updates,
or deletes a child's intent record.

**I8 — DAG metadata exclusivity.** `_parents` and `_children` are exclusively
managed by `writeIntent` and `deleteIntent`. No other code path modifies
these fields. (`updateIntent` was eliminated — see §4.3.)

### Proof: Cycles Are Structurally Impossible

`_parents` is set at creation time (I4) and never modified afterward.
`writeIntent` on an existing key requires the same parents (idempotent
update — §4.1) or rejects the call; it never changes `_parents`. The only
way to introduce a cycle A→B→...→A would be to create A with B as a parent
while B (directly or transitively) already has A as a parent. But:

- If A already exists and B lists A as an ancestor, then creating A with
  parent B requires the same parents A already has (idempotent update). Since
  A already exists, its parents are fixed — they cannot be changed to include B.
- If A does not exist, then B cannot list A as an ancestor (I3 — no dangling
  references). Creating A with parent B is safe.

In either case, no cycle can form. `_parents` immutability plus I4 and I5
make cycles structurally impossible without runtime cycle detection.

## 4. Core Operations

### 4.1 writeIntent(cs, operation, resource, params, parents)

Creates a new intent record and registers with all declared parents.

```go
func (n *Node) writeIntent(cs *ChangeSet, op, resource string, params map[string]string, parents []string) error
```

The `parents` parameter may be nil or empty for root resources.

**Preconditions:**
- Every resource key in `parents` has an existing intent record (I4)
- If intent already exists at `resource`: `parents` must equal the existing
  `_parents` (same-parent idempotent update). Different parents → error.

**Actions:**
1. Check if intent already exists at `resource`:
   - If exists and `parents` match existing `_parents` → idempotent update:
     replace params, preserve `_parents` and `_children`, skip parent
     registration (child is already in each parent's `_children`). Go to step 3.
   - If exists and `parents` differ → refuse with a precondition error
     (caller must delete and recreate to change parents)
2. For each parent P in `parents` (new intent only):
   - Read P's intent record from configDB
   - If P does not exist → refuse with a precondition error (I4)
   - Append `resource` to P's `_children` CSV
   - Add updated P intent record to ChangeSet (via `cs.Add`)
   - Apply P update to the projection immediately (both modes — so
     subsequent `writeIntent` calls within the same operation see it)
3. Build intent fields with `_parents` = CSV of `parents`,
   `_children` = existing children (idempotent update) or "" (new)
4. Add intent record to ChangeSet (via `cs.Prepend`)
5. Apply to the projection (both modes)

**Post-conditions:**
- Intent record exists at `resource` with `_parents` set
- Each parent's `_children` includes `resource`
- I2 holds

**Error format:** a precondition error (409) — the record the request needs
does not exist:
```
precondition failed for device.create-vlan on vlan|100: parent record exists (vlan|100 needs device, which does not exist)
```

### 4.2 deleteIntent(cs, resource)

Removes an intent record and deregisters from all parents.

```go
func (n *Node) deleteIntent(cs *ChangeSet, resource string) error
```

**Preconditions:**
- `_children` is empty (I5) — if the record exists and has children, a
  `ConflictError` (409): the record is in use
- If the record does not exist, `deleteIntent` returns nil (idempotent no-op)

**Actions:**
1. Read own intent record; if nil → return nil (nothing to delete)
2. If `_children` is non-empty → refuse with a `ConflictError` (I5)
3. For each parent P in `_parents`:
   - Read P's intent record from configDB
   - Remove `resource` from P's `_children` CSV
   - Add updated P intent record to ChangeSet
   - Apply P update to the projection immediately (both modes)
4. Add delete entry for own intent to ChangeSet (via `cs.Delete`)
5. Delete from the projection (both modes)

**Post-conditions:**
- No intent record at `resource`
- No parent lists `resource` in `_children`
- I2 and I3 hold

**Error format:** a `ConflictError` (409), whose `references` — on the wire,
in the error's `data` — list every child:
```
vlan '100' has 2 references: interface|Ethernet0|vlan|100, macvpn|100
```

It is a different error type from a missing record's precondition error, so a
caller can tell "in use" from "absent" (DESIGN_PRINCIPLES_NEWTRON §13).

### 4.3 updateIntent — Eliminated

`updateIntent` was eliminated. All intent modifications go through
`writeIntent` (idempotent update with same parents) or `deleteIntent` +
`writeIntent` (parent change). Domain parameters that change are handled
by delete-and-recreate.

## 5. Authority Model

### 5.1 Children declare parents

When an operation calls `writeIntent`, it passes the `parents` parameter.
The operation code determines its own parents from the arguments it received:

```go
// createVLANMembership knows the membership depends on the interface and the VLAN
key := vlanMembershipKey(i.name, vlanID) // "interface|Ethernet0|vlan|100"
parents := []string{"interface|" + i.name, "vlan|" + strconv.Itoa(vlanID)}
n.writeIntent(cs, op, key, params, parents)
```

The parent does not participate in this decision.

### 5.2 Children register with parents

`writeIntent` auto-appends the child to each parent's `_children`. No
parent code is involved. The parent's `_children` field grows passively.

### 5.3 Children deregister from parents

`deleteIntent` auto-removes the child from each parent's `_children`. No
parent code is involved. The parent's `_children` field shrinks passively.

### 5.4 Parents are passive

A parent intent record never calls `writeIntent` or `deleteIntent` targeting
a child resource key. Parents only read their own `_children` (implicitly,
via `deleteIntent`'s emptiness check).

### 5.5 Orchestrators are not parents

`RemoveService` is an orchestrator that calls each sub-operation's reverse
method. Each reverse method deletes its own intent (the child deletes itself
via `deleteIntent`). The orchestrator invokes the child's own domain method —
it does not reach into the child's intent record.

```
RemoveService (a bridged service on Ethernet0, VLAN 300) orchestrates:
  1. n.deleteIntent("interface|Ethernet0|service")  → the binding deletes itself,
                                                       deregisters from interface, service, VLAN
  2. iface.destroyVLANMembership(300)    → interface|Ethernet0|vlan|300 deletes itself,
                                            deregisters from interface + VLAN
  3. iface.destroyInterfaceIntent()      → interface|Ethernet0 deletes itself if nothing
                                            else is on the port
  4. n.destroyBridgeDomain(300, …)       → vlan|300 deletes itself on its last consumer
```

The distinction: the orchestrator *calls methods*. The parent *is a record*.
Methods may trigger `deleteIntent` on child records, but the parent record
itself never writes to children.

### 5.6 No cascade deletes

`deleteIntent` on a parent with non-empty `_children` fails. Period.

The caller must explicitly remove all children first, in the correct order,
using each child's own reverse domain method. There is no "force delete" or
"delete with cascade" option.

This is intentional: cascade deletes would require the parent to know how to
tear down each child type — violating the single-responsibility principle and
creating a second code path for every teardown operation.

**Implementation note**: `cascadeDeleteChildren` was a temporary helper that
violated this principle. It has been eliminated. `deleteIntent` failure is
the sole enforcement mechanism — callers must handle the error by removing
children explicitly in the correct order.

## 6. Ordering

### 6.1 Creation: Top-Down

Parents are created before children. Enforced mechanically by I4: `writeIntent`
fails if a declared parent does not exist.

```
CreateVLAN(100)                     → vlan|100, _parents: [device]
ConfigureInterface(Eth0, VLAN=100)  → interface|Ethernet0, _parents: [device]  (if absent)
                                    → interface|Ethernet0|vlan|100,
                                      _parents: [interface|Ethernet0, vlan|100]  ✓
Node.BindMACVPN(100, 20100)         → macvpn|100, _parents: [vlan|100]  ✓
```

Attempting child-first:
```
ConfigureInterface(Eth0, VLAN=100)  → refused (409): vlan|100 does not exist
```

### 6.2 Deletion: Bottom-Up

Children are removed before parents. Enforced mechanically by I5: `deleteIntent`
fails if `_children` is non-empty.

```
DeleteVLAN(100)                     → ERROR: children [interface|Ethernet0|vlan|100, macvpn|100]
UnconfigureInterface(Eth0)          → deletes interface|Ethernet0|vlan|100 (deregisters from
                                      vlan|100), then interface|Ethernet0
UnbindMACVPN(100)                   → deletes macvpn|100, deregisters from vlan|100
DeleteVLAN(100)                     → OK: _children = [] → deletes vlan|100  ✓
```

### 6.3 Reconstruction Ordering

`IntentsToSteps` performs a topological sort of the DAG to determine
reconstruction order:

1. Read all NEWTRON_INTENT records
2. Build the DAG from `_parents`/`_children` fields
3. Topological sort (Kahn's algorithm): parents before children
4. Replay steps in topological order

Ties within the same topological level are broken by resource key
(deterministic). This automatically handles new operation types — no
manually maintained priority numbers are needed.

Side-effect records (`interface-init`, `deploy-service`) are not steps — the
first child that replays re-creates them. Their dependencies still count: the sort
passes through a side-effect record to its own parents, so a record parented on
one is ordered after whatever that record depends on. A LAG's routed association
hangs on the LAG's `interface-init` identity, which hangs on
`portchannel|PortChannel1`; the pass-through is what replays the IP after the
PortChannel exists. A dependency the identity does not carry still needs its own
edge: a BGP peer replays after the IP it uses because it is a child of the record
that supplies that IP (§10.17), not merely of the interface identity.

### 6.4 Order Enforcement Subsumed by the DAG

| Former mechanism | DAG replacement |
|---|---|
| `stepPriority` map | Topological sort of DAG |
| `pc.RequireACLExists()` | I4: parent must exist |
| `DependencyChecker.IsLastVRFUser()` | Check `vrf|NAME._children` emptiness |
| `DependencyChecker.IsLastACLUser()` | Check `acl|NAME._children` emptiness |
| `DependencyChecker.IsLastVLANUser()` | Check `vlan|ID._children` emptiness |

**What remains independent of the DAG:**
- CONFIG_DB entry ordering within a ChangeSet (Redis/SONiC daemon processing
  order — leafref dependencies between CONFIG_DB entries)
- State-based preconditions (device connected, locked, admin_status)
- State-based CONFIG_DB preconditions (`RequireVLANExists`, `RequireVRFExists`) —
  these validate that the CONFIG_DB table entry exists, complementing the DAG's
  I4 check which validates that the intent record exists
- `RefreshService` CONFIG_DB scanning (observation of ground truth, not
  teardown — justified exception per intent-audit-checklist.md)

## 7. Dual-Tracking Elimination

The system uses `_children` exclusively for parent-child relationship
tracking. The former dual-tracking approach — where child operations called
`updateIntent` on the parent to maintain CSV fields (`members`, `rules`,
`vni`) — has been eliminated. Parent destroy operations do not enumerate
children; children must be removed first (§5.6). The parent's destroy
function reduces to deleting its own CONFIG_DB entry and its own intent record.

| Former dual-tracking field | On parent | Replaced by |
|---|---|---|
| `members` | `vlan\|ID` | `_children` |
| `vni` | `vlan\|ID` | `_children` (VNI in child intent) |
| `rules` | `acl\|NAME` | `_children` for standalone ACLs; `FieldRules` CSV retained on service-created ACL intents for self-sufficient teardown |
| `members` | `portchannel\|NAME` | `_children` |
| `route_policy_keys` | `service\|NAME` | Retained on the deploy-service intent for self-sufficient route policy teardown |

The `_children` field provides the same dependency information for most
resources. Two fields are retained as intent params rather than replaced
by `_children`: `rules` (on service-created ACL intents) and
`route_policy_keys` (on the `service|NAME` deploy-service intent). These are kept for
self-sufficient teardown — the reverse operation reads them from the
intent record to know exactly which policy objects to clean up, without
re-resolving specs.

**Consequence: simpler destroy functions.** `destroyVlanConfig` is now
"delete VLAN" — not "read members from intent, generate VLAN_MEMBER deletes,
read VNI, generate VXLAN_TUNNEL_MAP deletes, delete VLAN". The VLAN_MEMBER
and VXLAN_TUNNEL_MAP entries are already deleted when the children are removed.

## 8. Destroy Function Simplification

Every destroy function follows the same pattern:

```go
func (n *Node) DeleteVLAN(ctx context.Context, vlanID int) (*ChangeSet, error) {
    intentKey := "vlan|" + strconv.Itoa(vlanID)
    cs, err := n.op("delete-vlan", vlanResource(vlanID), ChangeDelete,
        func(pc *PreconditionChecker) { pc.RequireVLANExists(vlanID) },
        func() []sonic.Entry { return deleteVlanConfig(vlanID) })
    if err != nil {
        return nil, err
    }
    if err := n.deleteIntent(cs, intentKey); err != nil {
        return nil, err // I5: a ConflictError naming the children
    }
    return cs, nil
}
```

The CONFIG_DB deletes and the `deleteIntent` deregistration build one
ChangeSet. When `deleteIntent` refuses, the operation returns the error and
nothing is delivered: `Execute` restores the intent DB, and the next
operation rebuilds the projection from it.

The function does not enumerate members, VNI mappings, IRBs, or any other
child resources. If any children still exist, `deleteIntent` refuses with a
`ConflictError` listing them. The caller must remove children first using their own domain
reverse methods.

This applies uniformly to all container resources:

| Resource | Current destroy logic | DAG destroy logic |
|---|---|---|
| VLAN | Read members, VNI from intent; generate child deletes | Delete VLAN entry + own intent |
| ACL | Read rules from intent; generate ACL_RULE deletes | Delete ACL_TABLE entry + own intent |
| PortChannel | Read members from intent; generate PC_MEMBER deletes | Delete PORTCHANNEL entry + own intent |
| VRF | Delete VRF entry + intent (current — already simple) | Same |

## 9. Composite Operations

Composite operations (ApplyService, SetupDevice) orchestrate multiple
primitive operations within a single method call.

### 9.1 ApplyService

ApplyService is a *composite*: it assembles the infrastructure it delivers on —
the VLAN, the L2VNI (for evpn types, from the service's macvpn), the VRF, and for
an irb the SVI gateway — reusing whatever the operator already authored
(idempotent), then writes one **binding**. It calls the same primitives an
operator would (`CreateVLAN`, `bindMacvpn`, `CreateVRF`, `configureIrb`, …), so
the disaggregated and composite paths produce identical intents.

The binding is a sub-resource, `interface|INTF|service` (§10.7.1) — **not** the
bare interface intent. Its `INTF` is the service's delivery point, which varies by
service type:

- **routed / bridged / evpn-bridged** deliver on the access port — the binding is
  `interface|<port>|service`.
- **irb / evpn-irb** deliver on the IRB (the SVI) — the binding is
  `interface|Vlan{N}|service`. The gateway is the one delivery point for the whole
  bridge domain (`irb-service-redesign.md`).

The binding parents to the delivery-point interface's identity record plus the
service's infrastructure intents (§10.7.1). Membership is *decoupled*: an access
port joins the bridge domain through its own membership record
`interface|<port>|vlan|<ID>` (§10.7.2), a child of the port's identity and of
`vlan|ID`, independent of any service on the IRB. The tree for an irb service
(`irb-service-redesign.md`):

```
device
  ├── vlan|100                               (create-vlan)
  │     ├── interface|EthernetN|vlan|100      (configure-interface)   [members]
  │     └── interface|Vlan100                 (configure-irb; + vrf|X) [the IRB]
  │           └── interface|Vlan100|service   (apply-service)         [the binding]
  └── interface|EthernetN                     (interface-init)        [the port's identity;
                                                                        also a parent of its membership]
```

Interface sub-resource intents the service also writes (QoS, ACL bindings) declare
the delivery-point interface as parent (§10.10.1).

RemoveService orchestrates bottom-up and reference-aware: it removes the binding's
own sub-resource children (QoS, ACL bindings), then the `interface|INTF|service`
binding, then reaps each piece of composed infrastructure — SVI, VRF, L2VNI, VLAN
— only when no other consumer remains (`childlessExcept`). The one exception is an
irb's own EVPN VLAN/L2VNI, which outlives the L3 service; see
`irb-service-redesign.md` for the per-type reap.

### 9.2 Same-ChangeSet Parent-Child Creation

When a composite operation creates a parent and child in the same ChangeSet,
the parent must be visible in configDB before the child's `writeIntent` runs
(I4). Two approaches:

**Approach A — Sequential projection updates.** After writing the parent
intent entry to the ChangeSet, apply it to the projection immediately
(both modes do this inline via `op()` → `render()`). The child's
subsequent `writeIntent` sees the parent in the projection.

This works when the composite calls primitive methods sequentially:
```go
csVLAN, _ := n.CreateVLAN(ctx, 100, ...)  // writes vlan|100 intent, renders into projection
csSvc, _  := iface.ApplyService(ctx, ...)  // writeIntent sees vlan|100 in projection
cs.Merge(csVLAN, csSvc)
```

**Approach B — Pending intent tracking.** `writeIntent` checks both configDB
AND a "pending" set of intents added to the current ChangeSet. This handles
the case where parent and child are created within a single method's ChangeSet.

The choice between approaches is an implementation decision. The invariant is
the same: parent must be visible (in configDB or pending) when child
`writeIntent` executes.

### 9.3 SetupDevice — Universal Root

`device` is the sole root of the entire DAG. Every other intent record is a
direct or transitive child of `device`. This provides two guarantees:

1. **The entire intent tree is discoverable from a single entry point.**
   Reading `device._children`, then recursively reading each child's
   `_children`, enumerates every intent record on the device.

2. **Baseline cannot be torn down while resources exist.**
   `deleteIntent("device")` refuses if any children remain — which means
   VLANs, VRFs, ACLs, services, etc. must all be removed first.

SetupDevice writes the `device` intent as a root (no parents). Baseline
sub-operations (loopback, BGP globals, VTEP) do not write individual intent
records — their collective reverse is full reconcile (topology mode), not
individual teardown.

SetupDevice cannot be "redone" incrementally. To change baseline
configuration, reconcile the device in full mode.

### 9.4 Full Reconcile Bypasses the DAG

Full reconcile (`POST /intent/reconcile`, default mode, delivered via
`ConfigDBClient.ReplaceAll`) replaces every newtron-owned key atomically — it
DELs every key in each owned table and HSETs the new state, including all
NEWTRON_INTENT records. This is the one operation that bypasses DAG
enforcement:

- It does not call `deleteIntent` for existing records
- It does not check `_children` emptiness
- It does not deregister from parents

Instead, the abstract Node that builds the projection runs SetupDevice,
CreateVLAN, ApplyService etc. in order, accumulating fresh intent records
with correct DAG links. `ReplaceAll` delivers the resulting projection —
including the entire intent DAG — atomically.

This is consistent with the broader principle that provisioning is the one
operation where intent replaces reality. Topology-mode reconcile is the
substrate implementation of Day-1 provisioning; delta reconcile (drift
repair) operates within the DAG by patching individual entries.

## 10. Complete Intent Record Catalog

This section is the authoritative reference for every NEWTRON_INTENT record
in the system. It is organized **by intent record** — for each resource key
pattern, every operation that creates, updates, or deletes that intent is
listed.

Notation:
- **Create** = `writeIntent` (creates the record)
- **Delete** = `deleteIntent` (removes the record)
- **Read** = `GetIntent` (reads the record for teardown — listed to show which reverse ops consume the intent)

---

### 10.1 `device`

Universal root. Every other intent is a direct or transitive descendant.

| Action | Operation | Function | File |
|--------|-----------|----------|------|
| Create | setup-device | `SetupDevice` | baseline_ops.go |

**Parents**: `[]` (root — no parents)
**Reverse**: full reconcile (topology mode). No individual reverse operation.
`deleteIntent("device")` refuses if any children exist.

---

### 10.2 `vlan|ID`

VLAN container. Children include interface bindings (configure-interface,
apply-service in bridged mode), MAC-VPN bindings, and IRB configs.

| Action | Operation | Function | File |
|--------|-----------|----------|------|
| Create | create-vlan | `CreateVLAN` | vlan_ops.go |
| Read | (destroy) | `destroyVlanConfig` | vlan_ops.go |
| Delete | delete-vlan | `DeleteVLAN` | vlan_ops.go |

**Parents**: `[device]`
**Children**: interface bindings, MAC-VPN bindings, IRB configs — tracked via `_children`.

---

### 10.3 `vrf|NAME`

VRF container. Children include interface bindings (configure-interface,
apply-service in routed/IRB mode), IP-VPN bindings, and static routes.

| Action | Operation | Function | File |
|--------|-----------|----------|------|
| Create | create-vrf | `CreateVRF` | vrf_ops.go |
| Delete | delete-vrf | `DeleteVRF` | vrf_ops.go |

**Parents**: `[device]`

---

### 10.4 `acl|NAME`

ACL table. Can be created standalone or by `ApplyService` for shared filter ACLs.
Children include ACL rules and interface ACL bindings.

| Action | Operation | Function | File |
|--------|-----------|----------|------|
| Create | create-acl | `CreateACL` | acl_ops.go |
| Create | apply-service (shared ACL) | `ApplyService` | service_ops.go |
| Read | (destroy) | `deleteAclTableConfig` | acl_ops.go |
| Delete | delete-acl | `DeleteACL` | acl_ops.go |
| Delete | remove-service (last ACL user) | `removeSharedACL` | service_ops.go |

**Parents**: `[device]`
**Note**: `CreateACL` and `ApplyService` both write the same resource key format.
Two creators for one intent — the ACL is shared infrastructure. `RemoveService`
deletes the ACL intent only when it is the last consumer (via `_children` check).
Per-rule child intents (`acl|NAME|RULE`, §10.15) exist for the "is last user"
ACL teardown path.

---

### 10.5 `portchannel|NAME`

PortChannel container. Children include member intents.

| Action | Operation | Function | File |
|--------|-----------|----------|------|
| Create | create-portchannel | `CreatePortChannel` | portchannel_ops.go |
| Read | (destroy) | `destroyPortChannelConfig` | portchannel_ops.go |
| Delete | delete-portchannel | `DeletePortChannel` | portchannel_ops.go |

**Parents**: `[device]`
**Note**: Per-member child intents (`portchannel|NAME|MEMBER`, §10.16) encode
membership via `_children`. Once created, a PortChannel can be configured as
an interface via `ConfigureInterface` or `ApplyService`, which writes a separate
`interface|PortChannel100` intent with the appropriate role parents (`[vlan|ID]`,
`[vrf|NAME]`, etc.).

---

### 10.6 `evpn-peer|ADDR`

EVPN overlay BGP peer (loopback-to-loopback eBGP). Leaf intent — no children.

| Action | Operation | Function | File |
|--------|-----------|----------|------|
| Create | add-bgp-evpn-peer | `AddBGPEVPNPeer` | bgp_ops.go |
| Delete | remove-bgp-evpn-peer | `RemoveBGPEVPNPeer` | bgp_ops.go |

**Parents**: `[device]`

---

### 10.6.1 `service|NAME`

The per-service record of a BGP-routing service (`deploy-service`): it owns the
CONFIG_DB objects the service shares across every interface it is applied to —
route maps, prefix and community sets, the peer group for a shared or default
VRF. Created by the first `ApplyService` of a service with BGP routing,
idempotently updated by later applies, and deleted by the `RemoveService` that
removes its last binding. A side-effect operation: never exported as a topology
step; replaying the first binding re-creates it.

| Action | Operation | Function | File |
|--------|-----------|----------|------|
| Create / update | deploy-service (side effect of apply-service) | `ApplyService` | service_ops.go |
| Delete | (side effect of the last remove-service) | `RemoveService` | service_ops.go |

**Parents**: `[device]`. Each binding of the service (§10.7.1) is a child, so the
record lives exactly as long as the service is applied anywhere on the device.
`route_map_in`, `route_map_out` and `route_policy_keys` are recorded on it for
self-sufficient teardown of the shared policy objects (§7).

---

### 10.7 `interface|INTF`

The interface's identity record: it means only that newtron manages this
interface. Everything newtron puts on the interface is a child of it — its
properties (§10.10), ACL and QoS bindings (§10.8, §10.9), BGP peer (§10.17),
service binding (§10.7.1), and its association: VLAN membership (§10.7.2) or
routed IP/VRF (§10.7.3). A physical port pre-exists, so there is no
`CreateInterface`; the first operation that puts anything on the interface creates
the identity (`createInterfaceIntent`), and the operation that removes its last
child removes it (`destroyInterfaceIntent`). The IRB is the exception: its identity
is its `configure-irb` record, `interface|Vlan{ID}` (§10.12), because an SVI exists
only once configured.

| Action | Operation | Function | File |
|--------|-----------|----------|------|
| Create | `interface-init` (side effect of the first operation on the interface) | `createInterfaceIntent` | interface_ops.go |
| Delete | (side effect of removing the interface's last child) | `destroyInterfaceIntent` | interface_ops.go |
| Delete (full wipe) | unconfigure-interface | `UnconfigureInterface` | interface_ops.go |

**Parents**: `[device]`; for a PortChannel also `portchannel|NAME`, so the LAG
cannot be deleted while anything is configured on it (e.g. `interface|PortChannel100`
→ `[device, portchannel|PortChannel100]`).

The identity never changes its parents, so the order in which records are put on an
interface does not matter: a property set before a VLAN join and one set after it
hang off the same record. `interface-init` is a side-effect operation — it is never
exported as a topology step; replaying any child re-creates it.

**`unconfigure-interface` is a full wipe.** It removes every child through its own
reverse, leaves first as the DAG orders them — a BGP peer before the routed
association that supplies its IP — then the identity, returning the interface to
unmanaged. A property is cleared back to its default (`clear-property`), not left
behind. An IRB keeps its identity, the `configure-irb` record, which
`unconfigure-irb` removes. It is refused while a service is bound (`remove-service`
owns that teardown).

---

### 10.7.1 `interface|INTF|service`

The service binding — the single intent an `ApplyService` composite writes to
record a service delivered on an interface (§9.1). `INTF` is the delivery point:
the access port for routed/bridged/evpn-bridged, the IRB (`Vlan{N}`) for
irb/evpn-irb.

| Action | Operation | Function | File |
|--------|-----------|----------|------|
| Create | apply-service | `ApplyService` | service_ops.go |
| Read | refresh-service | `RefreshService` (remove + reapply) | service_ops.go |
| Delete | remove-service | `RemoveService` | service_ops.go |

**Parents**: the delivery-point interface's identity record plus the service's
infrastructure intents (`bindingParents` = `["interface|INTF"] + intentParents`,
varying by type):
- routed: `[interface|INTF, vrf|NAME]`
- bridged / evpn-bridged: `[interface|INTF, vlan|ID]`
- irb / evpn-irb: `[interface|Vlan{N}, vlan|ID, vrf|NAME]`

Neither the interface record nor the infrastructure can be deleted while the
binding exists; RemoveService reaps composed infrastructure reference-aware (§9.1).

---

### 10.7.2 `interface|INTF|vlan|ID`

The interface's membership in VLAN `ID` — untagged (access) or tagged (trunk). One
record per VLAN: an interface is a tagged or an untagged member of a VLAN, never
both, and it has at most one untagged VLAN. The bridged / evpn-bridged service
composite joins through the same function (`createVLANMembership`) and reaps the
membership with the service. That function owns every join's checks and the
per-member policy a member receives from an irb service on the VLAN (§4 of
irb-service-redesign.md); `destroyVLANMembership` withdraws both.

| Action | Operation | Function | File |
|--------|-----------|----------|------|
| Create (untagged) | configure-interface `{vlan_id}` | `ConfigureInterface` → `createVLANMembership` | interface_ops.go |
| Create (tagged) | add-trunk-vlan (configure-interface `{vlan_id, tagged: true}`) | `ConfigureInterface` → `createVLANMembership` | interface_ops.go |
| Delete (tagged) | remove-trunk-vlan | `RemoveTrunkVLAN` → `destroyVLANMembership` | interface_ops.go |
| Delete (any) | unconfigure-interface, remove-service (its own membership) | `destroyVLANMembership` | interface_ops.go |

**Parents**: `[interface|INTF, vlan|ID]`. The membership is a child of the VLAN, so
`delete-vlan` is refused while any interface is a member (I5). Nothing parents to a
membership, so it can always be removed, whatever else the interface carries.

An interface is bridged or routed, never both: joining a VLAN is refused while the
interface has a routed association (§10.7.3) or a routed service, and routing is
refused while it has any membership. Its L3 config has one author: a routed
association and a routed or evpn-routed service refuse each other, since each would
overwrite the other's base entry and address.

---

### 10.7.3 `interface|INTF|routed`

The interface's L3 association: its IP address and, optionally, its VRF binding.

| Action | Operation | Function | File |
|--------|-----------|----------|------|
| Create / update in mode | configure-interface `{ip, vrf}` | `ConfigureInterface` → `createRoutedAssociation` | interface_ops.go |
| Delete | unconfigure-interface | `UnconfigureInterface` → `destroyRoutedAssociation` | interface_ops.go |

**Parents**: `[interface|INTF]`, plus `vrf|NAME` when a VRF is bound — so a VRF
cannot be deleted while an interface is routed in it. Changing the VRF changes the
parents, so it is a delete and recreate (`unconfigure-interface`, then
`configure-interface`); changing only the IP is an in-mode update.

A BGP peer on the interface (§10.17) is also a child of this record when it
supplies the peer's IP.

---

### 10.8 `interface|INTF|acl|DIR`

ACL binding on an interface (ingress or egress). The direction is part of the
resource key (e.g., `interface|Ethernet0|acl|ingress`).

| Action | Operation | Function | File |
|--------|-----------|----------|------|
| Create | bind-acl | `BindACL` | interface_ops.go |
| Read | unbind-acl | `UnbindACL` (scans ingress+egress) | interface_ops.go |
| Delete | unbind-acl | `UnbindACL` | interface_ops.go |

**Parents**: `[interface|INTF, acl|NAME]` — multi-parent. The interface must
have an intent and the ACL table must exist before a binding can be created.
Neither parent can be deleted while the binding exists.

---

### 10.9 `interface|INTF|qos`

QoS policy binding on an interface.

| Action | Operation | Function | File |
|--------|-----------|----------|------|
| Create | bind-qos | `Interface.BindQoS` | qos_ops.go |
| Read | unbind-qos | `Interface.UnbindQoS` | qos_ops.go |
| Delete | unbind-qos | `Interface.UnbindQoS` | qos_ops.go |

**Parents**: `[interface|INTF]`

---

### 10.10 `interface|INTF|PROPERTY`

Port property intent (mtu, speed, admin_status, description). Each property
gets its own intent record (e.g., `interface|Ethernet0|mtu`, `interface|Ethernet0|speed`).

| Action | Operation | Function | File |
|--------|-----------|----------|------|
| Create | set-property | `SetProperty` | interface_ops.go |
| Create (overwrite) | set-property | `SetProperty` (called again with new value) | interface_ops.go |
| Delete | clear-property | `ClearProperty` | interface_ops.go |

**Parents**: `[interface|INTF]`
**Reverse**: `ClearProperty` deletes the property intent and removes the
CONFIG_DB field. `SetProperty` can also overwrite an existing property
(idempotent update with same parents). `writeIntent` on an existing key with the same
parents is treated as an idempotent update: params are replaced, `_parents`
and `_children` are preserved, and no parent re-registration occurs (the
child is already in the parent's `_children`). If a `writeIntent` call
targets an existing key with *different* parents, it is an error — the caller
must delete and recreate. `SetProperty` always uses the same parent
(`interface|INTF`), so the idempotent path applies. A property record stays
until `clear-property` or `unconfigure-interface` removes it.

### 10.10.1 Interface Intent as Anchor

The identity record `interface|INTF` (§10.7) is the anchor for every
interface-scoped record. Each sub-resource operation (`SetProperty`, `BindACL`,
`BindQoS`, `AddBGPPeer`, `ApplyService`, `ConfigureInterface`) declares it as a
parent, creating it first if it does not exist (`createInterfaceIntent`). Every
operation that removes a record from the interface calls `destroyInterfaceIntent`
afterwards, which removes the identity once it has no children left — so a
managed interface always has exactly one identity record, and an interface with
nothing on it has none.

The association records (§10.7.2, §10.7.3) are children of the identity like any
other sub-resource, with a second parent — the VLAN or VRF. Keeping the
association off the identity is what makes the order of operations irrelevant and
teardown complete: the identity never re-parents, and nothing hangs under an
association.

**Tree rendering**: When a parent resource (like `vlan|100`) lists an
interface record as a child (a membership), the tree display shows it as a leaf —
the interface's other records are shown under the interface's own subtree
(§12.3.1).

---

### 10.11 `macvpn|VLANID`

Node-level MAC-VPN binding (maps VLAN to VNI via VXLAN tunnel). Creates
VXLAN_TUNNEL_MAP and SUPPRESS_VLAN_NEIGH entries.

| Action | Operation | Function | File |
|--------|-----------|----------|------|
| Create | bind-macvpn | `Node.BindMACVPN` | evpn_ops.go |
| Read | unbind-macvpn | `Node.UnbindMACVPN` | evpn_ops.go |
| Delete | unbind-macvpn | `Node.UnbindMACVPN` | evpn_ops.go |

**Parents**: `[vlan|ID]`

---

### 10.12 `interface|Vlan{ID}` (IRB)

IRB (Integrated Routing and Bridging) configuration on a VLAN. Creates
VLAN_INTERFACE IP entries and SAG_GLOBAL anycast MAC. Uses the `interface|`
namespace because an IRB is a SONiC interface (`Vlan100`) — sub-resource
operations (BindACL, AddBGPPeer, BindQoS) parent to it like any other
interface.

| Action | Operation | Function | File |
|--------|-----------|----------|------|
| Create | configure-irb | `ConfigureIRB` | vlan_ops.go |
| Read | unconfigure-irb | `UnconfigureIRB` | vlan_ops.go |
| Delete | unconfigure-irb | `UnconfigureIRB` | vlan_ops.go |

**Parents**: `[vlan|ID]` always; `[vlan|ID, vrf|NAME]` when VRF is specified.
`ConfigureIRB` creates VLAN_INTERFACE entries with a `vrf_name` binding — the
IRB depends on the VRF existing. When no VRF is specified, the IRB is a
pure L2 SVI and depends only on the VLAN.

Sub-resources parent to `interface|Vlan{ID}` like any physical interface:
- `interface|Vlan100|acl|ingress` — ACL binding on the IRB
- `interface|Vlan100|bgp-peer` — BGP peer via the SVI
- `interface|Vlan100|qos` — QoS policy on the SVI

---

### 10.13 `ipvpn|IPVPN`

IP-VPN binding on a VRF, keyed by the IP-VPN (one L3VNI per device); the bound
VRF is recorded as `vrf_name`. Creates L3VNI mapping, transit VLAN, and route
targets.

| Action | Operation | Function | File |
|--------|-----------|----------|------|
| Create | bind-ipvpn | `BindIPVPN` | vrf_ops.go |
| Read | unbind-ipvpn | `unbindIpvpnConfig` | vrf_ops.go |
| Read | unbind-ipvpn | `UnbindIPVPN` | vrf_ops.go |
| Delete | unbind-ipvpn | `UnbindIPVPN` | vrf_ops.go |

**Parents**: `[vrf|NAME]`

---

### 10.14 `route|VRF|PREFIX`

Static route in a VRF. Leaf intent — no children.

| Action | Operation | Function | File |
|--------|-----------|----------|------|
| Create | add-static-route | `AddStaticRoute` | vrf_ops.go |
| Delete | remove-static-route | `RemoveStaticRoute` | vrf_ops.go |

**Parents**: `[vrf|NAME]` when VRF is specified; `[device]` for default VRF routes

---

### 10.15 `acl|NAME|RULE`

ACL rule. Each rule has its own intent record as a child of the ACL table.

| Action | Operation | Function | File |
|--------|-----------|----------|------|
| Create | add-acl-rule | `AddACLRule` | acl_ops.go |
| Delete | remove-acl-rule | `RemoveACLRule` | acl_ops.go |

**Parents**: `[acl|NAME]`

---

### 10.16 `portchannel|NAME|MEMBER`

PortChannel member. Each member has its own intent record as a child of the
PortChannel container. The kind prefix matches the parent container's kind.

| Action | Operation | Function | File |
|--------|-----------|----------|------|
| Create | add-pc-member | `AddPortChannelMember` | portchannel_ops.go |
| Delete | remove-pc-member | `RemovePortChannelMember` | portchannel_ops.go |

**Parents**: `[portchannel|NAME]`

---

### 10.17 `interface|INTF|bgp-peer`

BGP peer binding on an interface. Stores neighbor IP and remote AS for
self-sufficient teardown. The peer's update-source is the interface's IP, so the
record is also a child of the record that supplies that IP: the routed
association, or the service binding of a routed service. Replay therefore orders it
after its IP, and the IP's source cannot be removed while the peer stands (I5).

| Action | Operation | Function | File |
|--------|-----------|----------|------|
| Create | add-bgp-peer | `AddBGPPeer` | interface_bgp_ops.go |
| Read | remove-bgp-peer | `RemoveBGPPeer` | interface_bgp_ops.go |
| Delete | remove-bgp-peer | `RemoveBGPPeer` | interface_bgp_ops.go |

**Parents**: `[interface|INTF, interface|INTF|routed]` for a configured routed
interface; `[interface|INTF, interface|INTF|service]` when a routed service
supplies the IP; `[interface|Vlan{ID}]` on an IRB (its identity carries the IP).

---

### 10.18 Summary Table

Every intent resource key at a glance:

| Resource Key | Parents | Create | Delete |
|---|---|---|---|
| `device` | `[]` | SetupDevice | (full reconcile) |
| `vlan\|ID` | `[device]` | CreateVLAN | DeleteVLAN |
| `vrf\|NAME` | `[device]` | CreateVRF | DeleteVRF |
| `acl\|NAME` | `[device]` | CreateACL, ApplyService | DeleteACL, removeSharedACL |
| `portchannel\|NAME` | `[device]` | CreatePortChannel | DeletePortChannel |
| `evpn-peer\|ADDR` | `[device]` | AddBGPEVPNPeer | RemoveBGPEVPNPeer |
| `service\|NAME` | `[device]` | ApplyService (first binding) | RemoveService (last binding) |
| `interface\|INTF` | `[device]`; +`portchannel\|NAME` for a LAG | first operation on the interface | removal of its last child; UnconfigureInterface |
| `interface\|INTF\|service` | `[interface\|INTF]` + the service's infrastructure | ApplyService | RemoveService |
| `interface\|INTF\|vlan\|ID` | `[interface\|INTF, vlan\|ID]` | ConfigureInterface (untagged or tagged), ApplyService (bridged) | RemoveTrunkVLAN, UnconfigureInterface, RemoveService |
| `interface\|INTF\|routed` | `[interface\|INTF]` (+`vrf\|NAME`) | ConfigureInterface (routed) | UnconfigureInterface |
| `interface\|INTF\|acl\|DIR` | `[interface\|INTF, acl\|NAME]` | BindACL | UnbindACL |
| `interface\|INTF\|qos` | `[interface\|INTF]` | BindQoS | UnbindQoS |
| `interface\|INTF\|PROPERTY` | `[interface\|INTF]` | SetProperty | ClearProperty |
| `interface\|INTF\|bgp-peer` | `[interface\|INTF]` + the record supplying its IP | AddBGPPeer | RemoveBGPPeer |
| `macvpn\|VLANID` | `[vlan\|ID]` | Node.BindMACVPN | Node.UnbindMACVPN |
| `interface\|Vlan{ID}` | `[vlan\|ID]` or `[vlan\|ID, vrf\|NAME]` | ConfigureIRB | UnconfigureIRB |
| `ipvpn\|IPVPN` | `[vrf\|NAME]` | BindIPVPN | UnbindIPVPN |
| `route\|VRF\|PREFIX` | `[vrf\|NAME]` or `[device]` | AddStaticRoute | RemoveStaticRoute |
| `acl\|NAME\|RULE` | `[acl\|NAME]` | AddACLRule | RemoveACLRule |
| `portchannel\|NAME\|MEMBER` | `[portchannel\|NAME]` | AddPortChannelMember | RemovePortChannelMember |

### 10.19 Visual DAG

The first-parent tree. Every record descends from `device`; every record on an
interface descends from its identity `interface|INTF`.

Source: `docs/diagrams/intent-dag-tree.dot`

```

                           ┌──────────────────────────────────────────────────────────────────────┐
                           │                                                                      │
                           │                                            ┌──────────────────────┐  │  ┌────────────────────┐     ┌────────────────────────┐     ┌─────────────────────────┐
                           │                                            │ route|default|PREFIX │  │  │    service|NAME    │     │ interface|INTF|routed  │     │ interface|INTF|service  │
                           │                                            └──────────────────────┘  │  └────────────────────┘     └────────────────────────┘     └─────────────────────────┘
                           │                                              ▲                       │    ▲                          ▲                              ▲
                           │                                              │                       │    │                          │                              │
                           ▼                                              │                       │    │                          │                              │
┌──────────────────┐     ┌─────────────┐┌─────────────────────────┐     ┌─────────────────────────────────────────────────┐     ┌────────────────────────────────────────────────────────┐     ┌─────────────────────────┐
│ route|VRF|PREFIX │ ◀── │  vrf|NAME   ││    portchannel|NAME     │ ◀── │                                                 │ ──▶ │                                                        │ ──▶ │ interface|INTF|PROPERTY │
└──────────────────┘     └─────────────┘└─────────────────────────┘     │                                                 │     │                                                        │     └─────────────────────────┘
                           │              │                             │                                                 │     │                                                        │
                           │              │                             │                     device                      │     │                     interface|INTF                     │
                           ▼              ▼                             │                                                 │     │                                                        │
                         ┌─────────────┐┌─────────────────────────┐     │                                                 │     │                                                        │     ┌─────────────────────────┐
                         │ ipvpn|IPVPN ││ portchannel|NAME|MEMBER │     │                                                 │     │                                                        │ ──▶ │   interface|INTF|qos    │
                         └─────────────┘└─────────────────────────┘     └─────────────────────────────────────────────────┘     └────────────────────────────────────────────────────────┘     └─────────────────────────┘
                                                                          │                       │    │                          │                         │    │
                                                                          │                       │    │                          │                         │    │
                                                                          ▼                       │    ▼                          ▼                         │    ▼
                                                                        ┌──────────────────────┐  │  ┌────────────────────┐     ┌────────────────────────┐  │  ┌─────────────────────────┐
                                                                        │       acl|NAME       │  │  │   evpn-peer|ADDR   │     │ interface|INTF|acl|DIR │  │  │ interface|INTF|bgp-peer │
                                                                        └──────────────────────┘  │  └────────────────────┘     └────────────────────────┘  │  └─────────────────────────┘
                                                                          │                       │                                                         │
                                                                          │                       │                                                         │
                                                                          ▼                       │                                                         │
                                                                        ┌──────────────────────┐  │  ┌────────────────────┐     ┌────────────────────────┐  │
                                                                        │    acl|NAME|RULE     │  └▶ │      vlan|ID       │ ─┐  │ interface|INTF|vlan|ID │ ◀┘
                                                                        └──────────────────────┘     └────────────────────┘  │  └────────────────────────┘
                                                                                                       │                     │
                                                                                                       │                     │
                                                                                                       ▼                     │
                                                                                                     ┌────────────────────┐  │
                                                                                                     │ interface|Vlan{ID} │  │
                                                                                                     └────────────────────┘  │
                                                                                                     ┌────────────────────┐  │
                                                                                                     │   macvpn|VLANID    │ ◀┘
                                                                                                     └────────────────────┘
```

An interface's association records have a second parent: a VLAN membership is
also a child of its VLAN, and a routed association of its VRF, so neither the VLAN
nor the VRF can be deleted while an interface is in it. A BGP peer is also a child
of the record that supplies its IP (the routed association here; a routed service's
binding when the service supplies the address). An ACL binding (`interface|INTF|acl|DIR`) is also a
child of its `acl|NAME`, a service binding of its `service|NAME` and the
service's infrastructure (§10.7.1), and a LAG's identity of its
`portchannel|NAME`.

Source: `docs/diagrams/intent-dag-interface.dot`

```
                      ┌─────────────────────────┐
  ┌────────────────── │     interface|INTF      │ ─┐
  │                   └─────────────────────────┘  │
  │                     │                          │
  │                     │                          │
  │                     ▼                          │
  │  ┌──────────┐     ┌─────────────────────────┐  │
  │  │ vrf|NAME │ ──▶ │  interface|INTF|routed  │  │
  │  └──────────┘     └─────────────────────────┘  │
  │                     │                          │
  │                     │                          │
  │                     ▼                          │
  │                   ┌─────────────────────────┐  │
  │                   │ interface|INTF|bgp-peer │ ◀┘
  │                   └─────────────────────────┘
  │                   ┌─────────────────────────┐
  │                   │         vlan|ID         │
  │                   └─────────────────────────┘
  │                     │
  │                     │
  │                     ▼
  │                   ┌─────────────────────────┐
  └─────────────────▶ │ interface|INTF|vlan|ID  │
                      └─────────────────────────┘
```

### 10.20 Multi-Parent Example

An irb service binding depends on the IRB record and both the VLAN and VRF
infrastructure — three parents:

```
device
├── vlan|100 ─────────────────────┐
├── vrf|CUSTOMER ──────────────────┤
└── interface|Vlan100 ─────────────┤   (the IRB — configure-irb)
          ↑                        │
    interface|Vlan100|service ─────┘   (apply-service)
       _parents: interface|Vlan100, vlan|100, vrf|CUSTOMER
```

All three parents must exist before the binding can be created; none can be
deleted while the binding exists. RemoveService deletes the binding, which
deregisters from every parent; the composed infrastructure (SVI, VRF, VLAN) is
then reaped reference-aware — only what has no other consumer (§9.1).

### 10.21 Single-Root Discoverability

The entire intent tree is reachable from `device`:

```go
func WalkIntents(configDB *sonic.ConfigDB, visit func(resource string, intent *sonic.Intent)) {
    var walk func(resource string)
    walk = func(resource string) {
        fields := configDB.NewtronIntent[resource]
        if fields == nil { return }
        intent := sonic.NewIntent(resource, fields)
        visit(resource, intent)
        for _, child := range parseCSV(fields["_children"]) {
            walk(child)
        }
    }
    walk("device")
}
```

This enables:
- **Full device intent dump**: walk from `device`, print each record
- **Dependency analysis**: for any resource, walk parents to root
- **Orphan detection**: any intent NOT reachable from `device` is orphaned
- **DAG visualization**: walk produces a tree suitable for display

### 10.22 Completeness Verification

Every `writeIntent` call site in the codebase must appear in this catalog (§10).
Every `deleteIntent` call site must appear as a Delete action. Verify with:

```
grep -n 'writeIntent\|deleteIntent' pkg/newtron/network/node/*_ops.go
```

If a call site is not in this catalog, it is either a bug or a missing entry.

## 11. Health Checks

### 11.1 Bidirectional Consistency (I2)

For each intent record:
- For each P in `_parents`: verify P exists and P.`_children` contains self
- For each C in `_children`: verify C exists and C.`_parents` contains self

Violation indicates a partial write (crash between ChangeSet entries) or a
bug. Repair: add missing back-references, or remove stale forward-references.

### 11.2 Referential Integrity (I3)

For each intent record:
- For each P in `_parents`: verify P exists as an intent record
- For each C in `_children`: verify C exists as an intent record

Orphaned references (pointing to non-existent intents) indicate a child was
deleted without proper deregistration. Repair: remove the stale reference
from the parent's `_children`.

### 11.3 Orphan Detection

Find intent records with `_parents` listing a resource that doesn't exist.
These are "orphaned children" — they claim a parent that was deleted without
proper enforcement of I5. Repair depends on context: the child may need to
be deleted, or the parent may need to be recreated.

### 11.4 Health Check Implementation

There is no standalone `ValidateIntentDAG` health check in the current
implementation — the runtime guards I4 (parent existence on write) and
I5 (no delete with children) ensure operations cannot create the
violations described above in the first place. A diagnostic command
that scans for retroactive violations is reserved for future operator
tooling; the same DAG-walk logic is straightforward to re-derive when
that need arises.

## 12. CLI: `newtron intent tree`

### 12.1 Synopsis

```
newtron <device> intent tree [<resource-kind>[:<resource>]]
```

Displays the intent DAG as a tree, rooted at `device` or scoped to a
specific resource kind or resource.

### 12.2 Forms

**Full tree** — walk from `device`, print entire DAG:
```
$ newtron intent tree switch1
device (setup-device)
├── vlan|100 (create-vlan)
│   ├── interface|Ethernet0|vlan|100 (configure-interface) vlan_id=100 tagged=false
│   ├── macvpn|100 (bind-macvpn) vni=20100
│   └── interface|Vlan100 (configure-irb) vrf=CUSTOMER ip_address=10.10.100.1/24
├── vrf|CUSTOMER (create-vrf)
│   ├── interface|Ethernet4|routed (configure-interface) vrf=CUSTOMER ip=10.0.1.0/31
│   ├── ipvpn|CUSTOMER (bind-ipvpn) l3vni=1001 l3vni_vlan=1001
│   └── route|CUSTOMER|10.0.0.0/8 (add-static-route) next_hop=10.0.1.1
├── acl|EDGE_IN (create-acl)
│   ├── acl|EDGE_IN|RULE_10 (add-acl-rule)
│   ├── acl|EDGE_IN|RULE_20 (add-acl-rule)
│   └── interface|Ethernet0|acl|ingress (bind-acl) acl_name=EDGE_IN
├── interface|Ethernet0 (interface-init)
├── interface|Ethernet4 (interface-init)
└── evpn-peer|10.0.0.2 (add-bgp-evpn-peer) asn=65002
```

**Filter by resource kind** — show only resources matching the kind prefix
and their subtrees:
```
$ newtron intent tree switch1 vlan
vlan|100 (create-vlan)
├── interface|Ethernet0|vlan|100 (configure-interface) vlan_id=100 tagged=false
├── macvpn|100 (bind-macvpn) vni=20100
└── interface|Vlan100 (configure-irb) vrf=CUSTOMER ip_address=10.10.100.1/24

vlan|200 (create-vlan)
└── interface|Ethernet8|vlan|200 (add-trunk-vlan) vlan_id=200 tagged=true
```

**Filter by specific resource** — show one resource and its subtree:
```
$ newtron intent tree switch1 vlan:100
vlan|100 (create-vlan)
├── interface|Ethernet0|vlan|100 (configure-interface) vlan_id=100 tagged=false
├── macvpn|100 (bind-macvpn) vni=20100
└── interface|Vlan100 (configure-irb) vrf=CUSTOMER ip_address=10.10.100.1/24
```

**Filter by interface** — show an interface and its children:
```
$ newtron intent tree switch1 interface:Ethernet0
interface|Ethernet0 (interface-init)
├── interface|Ethernet0|vlan|100 (configure-interface) vlan_id=100 tagged=false
├── interface|Ethernet0|qos (bind-qos) policy=STRICT_PRIORITY
├── interface|Ethernet0|acl|ingress (bind-acl) acl_name=EDGE_IN
└── interface|Ethernet0|mtu (set-property) mtu=9100
```

**Ancestors mode** — show the path from a resource to the root:
```
$ newtron intent tree switch1 vlan:100 --ancestors
device (setup-device)
└── vlan|100 (create-vlan)
    ├── interface|Ethernet0|vlan|100 (configure-interface) vlan_id=100 tagged=false
    ├── macvpn|100 (bind-macvpn) vni=20100
    └── interface|Vlan100 (configure-irb) vrf=CUSTOMER ip_address=10.10.100.1/24
```

### 12.3 Output Format

Each line contains:

```
<tree-prefix> <resource-key> (<operation>) [<key>=<value> ...]
```

- **tree-prefix**: `├──`, `└──`, `│` connectors (Unicode box-drawing)
- **resource-key**: the NEWTRON_INTENT key (e.g., `vlan|100`, `interface|Ethernet0`)
- **operation**: the `operation` field from the intent record
- **params**: selected domain params displayed inline (omit `_parents`,
  `_children`, `state`, `operation`, lifecycle fields)

### 12.3.1 Multi-Parent Rendering

A DAG node with multiple parents appears as a child under each parent in a
full tree walk. To avoid redundant subtree expansion, the tree renderer
applies this rule:

**A child that has a different kind than its parent is rendered as a leaf
(no recursion into its children).** The child's own children are only shown
when the child is the root of the displayed subtree.

Example: `interface|Ethernet0|vlan|100` is a child of `vlan|100` and of the
interface's identity `interface|Ethernet0`. Under `vlan|100` it appears as a
leaf — the interface's other records (qos, acl binding, mtu) belong to the
interface's story, not the VLAN's. To see them, query the interface directly:
`newtron intent tree switch1 interface:Ethernet0`.

Similarly, `interface|Ethernet0|acl|ingress` is a child of both
`interface|Ethernet0` and `acl|EDGE_IN`. It appears as a leaf under
`acl|EDGE_IN` but with its full subtree under `interface|Ethernet0`.

### 12.4 Resource Kind Mapping

The `<resource-kind>` argument maps to resource key prefixes:

| Kind | Prefix match | Example |
|---|---|---|
| `device` | `device` | `device` |
| `vlan` | `vlan\|` | `vlan\|100`, `vlan\|200` |
| `vrf` | `vrf\|` | `vrf\|CUSTOMER` |
| `acl` | `acl\|` | `acl\|EDGE_IN`, `acl\|EDGE_IN\|RULE_10` |
| `portchannel` | `portchannel\|` | `portchannel\|PC1`, `portchannel\|PC1\|Ethernet8` |
| `evpn-peer` | `evpn-peer\|` | `evpn-peer\|10.0.0.2` |
| `interface` | `interface\|` | `interface\|Ethernet0`, `interface\|Vlan100`, `interface\|Ethernet0\|qos` |
| `ipvpn` | `ipvpn\|` | `ipvpn\|CUSTOMER` |
| `macvpn` | `macvpn\|` | `macvpn\|100` |
| `route` | `route\|` | `route\|CUSTOMER\|10.0.0.0/8` |

When `<resource-kind>:<resource>` is given, the resource key is constructed
as `<kind>\|<resource>` (e.g., `vlan:100` → `vlan\|100`).

### 12.5 Implementation

The tree is built server-side and rendered client-side:

1. **Server** (`node.go`): `buildTreeNode` walks `_children` depth-first from
   the root, building an `IntentTreeNode` tree. Cycle detection guards against
   corrupted data (should never trigger given I1). Children with a different
   kind than their parent are marked as leaves (§12.3.1 multi-parent rendering).

2. **API**: The tree is returned as a JSON structure via
   `GET /networks/{netID}/nodes/{node}/intent/tree`.

3. **CLI** (`cmd_intent.go`): `printIntentTree` renders the pre-built
   `IntentTreeNode` tree with Unicode box-drawing connectors. It does not
   access configDB directly.

The `intentKind` helper (`intent_ops.go`) extracts the kind prefix:

```go
// intentKind extracts the kind prefix from a resource key.
// "interface|Ethernet0|qos" → "interface", "device" → "device"
func intentKind(resource string) string {
    parts := strings.SplitN(resource, "|", 2)
    return parts[0]
}
```

### 12.6 API Endpoint

```
GET /networks/{netID}/nodes/{node}/intent/tree[?kind=vlan&resource=100&ancestors=true]
```

Returns the same tree structure as JSON for programmatic access:

```json
{
  "resource": "vlan|100",
  "operation": "create-vlan",
  "params": {"vlan_id": "100"},
  "children": [
    {
      "resource": "interface|Ethernet0",
      "operation": "configure-interface",
      "params": {"vlan_id": "100", "tagged": "false"},
      "children": []
    }
  ]
}
```

## 13. Reconstruction

### 13.1 Replay Uses the DAG

`IntentsToSteps` uses Kahn's algorithm for topological sorting:

1. Parse all intent records, build adjacency list from `_parents`/`_children`
2. Topological sort (Kahn's algorithm)
3. Convert each intent to a step in topological order
4. Replay against abstract Node

Each replayed operation calls `writeIntent` with appropriate parents, which
re-establishes the DAG in the abstract Node's projection.

### 13.2 `_parents` and `_children` in Topology Steps

`intentParamsToStepParams` does NOT export `_parents` or `_children` to
topology step parameters. These are DAG metadata maintained by `intent_ops.go`,
not operation arguments.

During replay, each operation derives its parents from its own arguments:
`ConfigureInterface(VLAN=100)` knows to declare parent `vlan|100`. The
parent relationship is a function of the operation's semantics, not a stored
parameter that needs to be passed through.

### 13.3 `NewIntent` Handling

`NewIntent` (which parses flat CONFIG_DB fields into an Intent struct) extracts
`_parents` and `_children` into dedicated fields on the Intent struct, just
as it extracts `operation`, `state`, and `name`. These fields are added to
`intentIdentityFields` so they are excluded from `Params`.

## 14. Schema

`_parents` and `_children` are added to the NEWTRON_INTENT table in
`schema.go`:

```go
"_parents":  {Type: FieldString, AllowEmpty: true},  // CSV of parent resource keys
"_children": {Type: FieldString, AllowEmpty: true},  // CSV of child resource keys
```

No YANG model exists for NEWTRON_INTENT (it is newtron-specific). Constraints
are derived from newtron usage patterns, consistent with the existing schema
entry comment.

## 15. Atomicity

### 15.1 Within a ChangeSet

`writeIntent` and `deleteIntent` add multiple entries to a single ChangeSet:
the child's own intent entry plus updates to each parent's `_children`. In
both modes, `op()` renders each entry into the projection sequentially as it
is added to the ChangeSet (so subsequent operations in the same composite
see the effect). In online mode, the assembled ChangeSet is applied to Redis
at Commit time one entry at a time, in order (`ChangeSet.Apply`); it is not a
transaction. Only full reconcile delivers in a single `MULTI/EXEC` pipeline
(`ReplaceAll`).

### 15.2 Partial Pipeline Delivery

Within a single ChangeSet, `writeIntent` adds multiple entries to the Redis
pipeline: updates to each parent's `_children` plus the child's own intent
record. If the process crashes or delivery fails part-way (e.g., parent
`_children` updated but child intent not yet written, or vice versa), I2 can be
violated on the device. No health check exists to detect this (§11.4); the
repair is reconcile, which rewrites the device's intent records from the
reconstructed intent DB.

Between ChangeSets in a composite operation (e.g., `ApplyService` creating
infrastructure then service intent), a crash can leave the first ChangeSet
applied and the second unapplied. This is an existing concern with
multi-ChangeSet operations, not specific to the DAG; reconcile repairs both
cases.

### 15.3 Concurrent Access

newtron uses lock-based concurrency control (Lock/Unlock on the Node). All
operations on a Node are serialized while the lock is held. Cross-node
operations do not share intent records (intent records are per-device). No
concurrent-write conflicts arise.

## 16. Architecture Characteristics

| Aspect | Mechanism |
|---|---|
| Graph structure | Single-rooted DAG (`device` is sole root) |
| Relationship tracking | `_parents`/`_children` fields on every intent record |
| Reference counting | Read `_children` field emptiness |
| Reconstruction ordering | Topological sort of DAG (Kahn's algorithm) |
| Prerequisite checks | `writeIntent` I4 enforcement (parent must exist) |
| Destroy functions | Delete own entry only; refuse if children exist (I5) |
| Sub-resource tracking | Own intent record per sub-resource |
| Baseline teardown | `deleteIntent("device")` refuses if any children exist |
| Full reconcile | `ReplaceAll` bypasses DAG, rebuilds it atomically |
| Discoverability | Walk from `device` — reachable = valid, unreachable = orphan |
| `writeIntent` on existing key | Idempotent update if same parents; error if different parents |
| `deleteIntent` behavior | Refuse if `_children` non-empty; deregister from parents |
| `updateIntent` | Eliminated (§4.3) |

## 17. Unified Pipeline Integration

The intent DAG integrates with the abstract Node's unified pipeline — the
same code path serves both physical (online) and abstract (offline) modes.

### 17.1 Same Code Path, Different Initialization

`op()` is the unified entry point in both modes. It runs preconditions,
generates entries, builds a ChangeSet, and calls `render()` to apply the
entries to the projection — always, before returning. Whether the ChangeSet
is later applied to Redis (online mode at Commit) or held as the device's
authoritative state (offline mode) is a delivery-stage concern, not an
`op()` concern. The DAG operations (`writeIntent`, `deleteIntent`) work
identically in both modes — they read parents from the projection, update
`_children`, and write the intent record.

### 17.2 ExportEntries Replaces Accumulated

`ExportEntries()` replaces the former `accumulated` slice. The projection
IS the state — `ExportEntries()` reads the final projection and exports
it for delivery. Intent records (including DAG metadata) are part of this
export.

### 17.3 Intent-Idempotent Primitives

**Shared infrastructure primitives are intent-idempotent**: if the intent
exists, the resource is managed — return an empty ChangeSet. This is a
2-line guard at the top of each shared infrastructure primitive:

```go
func (n *Node) CreateVLAN(ctx context.Context, vlanID int, ...) (*ChangeSet, error) {
    if n.hasIntent("vlan|" + strconv.Itoa(vlanID)) {
        return NewChangeSet(n.Name(), "create-vlan"), nil  // already managed
    }
    // ... proceed with creation
}
```

Shared infrastructure primitives that use this guard:
- `CreateVLAN`, `CreateVRF`, `BindIPVPN`, `BindMACVPN` (Node-level)
- `CreatePortChannel`, `CreateACL`, `ConfigureIRB`

Per-entity primitives (`ConfigureInterface`, `AddBGPPeer`, `BindACL`) do not
need the guard — mutual exclusivity or per-entity uniqueness prevents double
creation.

### 17.4 No cascadeDeleteChildren

`cascadeDeleteChildren` was eliminated. I5 enforcement (`deleteIntent` fails
if `_children` is non-empty) is the sole mechanism for ensuring correct
teardown ordering. Callers handle the error by removing children explicitly
in the correct order, using each child's own reverse domain method.

## 18. Design Principles

Three principles fall out of this architecture.

### 18.1 Intent DAG — Structural Dependencies Replace Scanning

A VLAN has members. An ACL has rules. A VRF has routes and interfaces. A
PortChannel has bonded ports. These parent-child relationships are knowable
at the moment the child is created — an interface that joins VLAN 100 knows
it depends on VLAN 100. The information exists; the question is where it
lives.

Before the DAG, it lived nowhere persistent. `DeleteVLAN` would scan
CONFIG_DB for VLAN_MEMBER entries. `DependencyChecker` would scan CONFIG_DB
tables to count remaining consumers of a VRF or ACL. Reconstruction would
consult a `stepPriority` map to determine operation ordering. Each mechanism
reimplemented the same structural knowledge — which resources depend on
which — in a different form, in a different file, with different failure
modes.

The intent DAG makes these relationships first-class. Every NEWTRON_INTENT
record carries two fields: `_parents` (what I depend on) and `_children`
(what depends on me). When an interface joins VLAN 100, its `writeIntent`
call declares `vlan|100` as a parent. The VLAN's `_children` field grows to
include the interface — automatically, as a side effect of `writeIntent`, not
through a separate tracking mechanism. When the interface leaves,
`deleteIntent` removes it from the VLAN's `_children`. The VLAN never
participates in either decision.

From these two fields, three capabilities follow mechanically:

**Creation ordering** is enforced by I4: `writeIntent` refuses if a declared
parent does not exist. An interface cannot join a VLAN that hasn't been
created. A QoS binding cannot be applied to an interface that has no intent.
No precondition check code is needed — the invariant is checked once, in
`writeIntent`, for every resource type.

**Deletion ordering** is enforced by I5: `deleteIntent` refuses if
`_children` is non-empty. A VLAN cannot be deleted while interfaces are
members. An ACL cannot be deleted while rules or bindings exist. No
`DependencyChecker` scan is needed — the answer is in the record.

**Reconstruction ordering** is a topological sort of the DAG. Parents before
children, deterministic within each level. No manually maintained priority
map is needed. When a new operation type is added, its reconstruction order
is determined by its parents, not by a number someone remembers to update.

Eight invariants govern the DAG (§3). The critical design decision is that
**children declare parents; parents are passive.** A child's `writeIntent`
registers with parents. A child's `deleteIntent` deregisters from parents.
Parents never write to children. This makes relationship maintenance
unidirectional and eliminates the coordination problem of bidirectional
updates across independent operations.

The DAG subsumes three ad-hoc mechanisms:

| Replaced mechanism | Replacement |
|---|---|
| `DependencyChecker` CONFIG_DB scanning | Read `_children` emptiness |
| `stepPriority` manual ordering | Topological sort of DAG |
| Dual-tracking CSV fields on parent intents | Per-child intent records with `_parents` links |

Dual-tracking — where child operations called `updateIntent` on the parent
to maintain CSV fields like `members` and `rules` — was eliminated. Each
child (ACL rule, PortChannel member, VLAN member) has its own intent record.
The parent's `_children` field replaces the CSV. The parent's destroy function
is "refuse if children exist" — children are removed first, by their own
domain reverse methods.

**Cascade deletes do not exist.** `deleteIntent` on a parent with children
fails. The caller must remove children explicitly, in the correct order,
using each child's own reverse method. This is intentional: cascade deletes
would require the parent to know how to tear down each child type, violating
single responsibility and creating a second code path for every teardown
operation.

**Full reconcile bypasses the DAG.** `ReplaceAll` replaces every
newtron-owned key atomically — including all intent records. It does not
call `deleteIntent` or check `_children`. The abstract Node that builds the
projection runs operations in order, accumulating fresh intent records with
correct DAG links. Topology-mode reconcile is the substrate implementation
of Day-1 provisioning — the one operation where intent replaces reality.

### 18.2 Kind-Prefixed Intent Keys

NEWTRON_INTENT is a single flat Redis hash namespace. CONFIG_DB tables carry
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

The convention is consistent with the Unified Naming Convention (CLAUDE.md):
CONFIG_DB tables carry the type in the table name, so keys don't repeat it.
NEWTRON_INTENT has one table for all types — therefore the key must carry the
type.

**Every intent key starts with its kind. No exceptions.**

### 18.3 Interface Intent as Anchor

An interface that the intent system doesn't know about has no business
hosting sub-resources that the intent system tracks. A QoS binding on an
unmanaged port, an ACL on an interface with no intent record, a property
change that has no parent to deregister from — these are orphans from
creation, invisible to dependency enforcement, unremovable by any reverse
operation that walks the DAG.

The rule: **every record on an interface is a child of the interface's identity
record.** The identity (`interface|INTF`) means only that newtron manages the
interface. It is created by whichever operation first puts something on the
interface and removed by whichever operation removes the last thing (§10.7). A
physical port pre-exists, so nothing else could own its identity.

What the interface *is* in the network — a member of VLANs, or routed in a VRF —
is not the identity. It is an association record of its own, a child of the
identity and of the VLAN or VRF:

```
interface|Ethernet0 (interface-init)
├── interface|Ethernet0|vlan|100 (configure-interface)   also a child of vlan|100
├── interface|Ethernet0|qos (bind-qos)
├── interface|Ethernet0|acl|ingress (bind-acl)           also a child of acl|EDGE_IN
└── interface|Ethernet0|mtu (set-property)
```

Keeping the association off the identity is what makes interface configuration
order-independent and teardown complete. The identity never changes its parents,
so a property set before a VLAN join hangs off the same record as one set after
it. Nothing parents to an association, so removing a membership never depends on
what else the interface carries. Shared resources keep their protection: the VLAN
and VRF are parents of the associations, so neither can be deleted while an
interface is in it.

Teardown respects the tree: `UnconfigureInterface` removes every record through
its own reverse, leaves first, then the identity. The interface is both
the point of service and the anchor of every record on it.
