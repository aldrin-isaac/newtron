package node

import (
	"errors"
	"fmt"

	"github.com/aldrin-isaac/newtron/pkg/util"
)

// PreconditionChecker helps build precondition checks.
// It uses *Node which provides access to both device state
// and network-level configuration through parent references.
type PreconditionChecker struct {
	node      *Node
	operation string
	resource  string
	errors    []error
}

// NewPreconditionChecker creates a new precondition checker
func NewPreconditionChecker(d *Node, operation, resource string) *PreconditionChecker {
	return &PreconditionChecker{
		node:      d,
		operation: operation,
		resource:  resource,
	}
}

// precondition returns a PreconditionChecker with RequireConnected + RequireLocked
// already called, since every write op needs both. This replaces requireWritable(d).
// In offline mode, connected/locked checks are skipped — the projection serves
// as the precondition state.
//
// Interface-scoped forward ops are additionally capability-gated here: when
// the op's registry entry declares Needs, the target interface's kind is
// checked against the capability matrix before any op logic runs (§13:
// prevent, don't detect). The lookup is by forward wire verb, so reverse
// ops never match — their exemption is structural, not a special case
// (§15: you must always be able to undo). Content-derived ops
// (contentDerivedOps) declare nil Needs and gate in-method.
func (n *Node) precondition(operation, resource string) *PreconditionChecker {
	pc := NewPreconditionChecker(n, operation, resource)
	if n.actuatedIntent {
		pc.RequireConnected().RequireLocked()
	}
	if spec, ok := opRegistry[operation]; ok && spec.Scope == ScopeInterface && len(spec.Needs) > 0 {
		pc.RequireInterfaceCapabilities(resource, spec.Needs...)
	}
	return pc
}

// RequireInterfaceCapabilities checks that the named interface's kind
// provides every listed capability — the per-kind operation gate. Two
// refusal forms: the kind lacks the capability outright ("a VLAN interface
// (IRB) does not support QoS binding"), or the kind provides it but a
// different operation owns its authoring — then the refusal redirects to
// the designed path instead of denying the capability's existence (the one
// case today: routed config on an IRB is authored via configure-irb).
func (p *PreconditionChecker) RequireInterfaceCapabilities(name string, caps ...InterfaceCapability) *PreconditionChecker {
	kind := interfaceKindOf(util.NormalizeInterfaceName(name))
	for _, c := range caps {
		if owner := authoringOwner(kind, c); owner != "" {
			p.errors = append(p.errors, util.NewPreconditionError(
				p.operation, p.resource,
				fmt.Sprintf("operation must own %s authoring for a %s", c, kind),
				fmt.Sprintf("%s on a %s is authored via %s", c, kind, owner)))
			continue
		}
		if !kind.HasCapability(c) {
			p.errors = append(p.errors, util.NewPreconditionError(
				p.operation, p.resource,
				fmt.Sprintf("interface must support %s", c),
				fmt.Sprintf("a %s does not support %s", kind, c)))
		}
	}
	return p
}

// RequireConnected checks that the device is connected
func (p *PreconditionChecker) RequireConnected() *PreconditionChecker {
	if !p.node.IsConnected() {
		p.errors = append(p.errors, util.NewPreconditionError(
			p.operation, p.resource, "device must be connected", ""))
	}
	return p
}

// RequireLocked checks that the device is locked
func (p *PreconditionChecker) RequireLocked() *PreconditionChecker {
	if !p.node.IsLocked() {
		p.errors = append(p.errors, util.NewPreconditionError(
			p.operation, p.resource, "device must be locked for changes", "use Lock() first"))
	}
	return p
}

// RequireInterfaceExists checks that an interface exists
func (p *PreconditionChecker) RequireInterfaceExists(name string) *PreconditionChecker {
	if !p.node.InterfaceExists(name) {
		p.errors = append(p.errors, util.NewPreconditionError(
			p.operation, p.resource, "interface must exist", fmt.Sprintf("interface '%s' not found", name)))
	}
	return p
}

// RequireInterfaceNotPortChannelMember checks that an interface is not a PortChannel member
func (p *PreconditionChecker) RequireInterfaceNotPortChannelMember(name string) *PreconditionChecker {
	if p.node.InterfaceIsPortChannelMember(name) {
		pc := p.node.GetInterfacePortChannel(name)
		p.errors = append(p.errors, util.NewPreconditionError(
			p.operation, p.resource, "interface must not be a PortChannel member",
			fmt.Sprintf("interface '%s' is member of %s", name, pc)))
	}
	return p
}

// RequireInterfaceUnconfigured checks that an interface carries no configuration
// of its own — no identity record, so no VLAN membership, routing, service,
// binding, or property. A LAG member takes its configuration from the LAG.
func (p *PreconditionChecker) RequireInterfaceUnconfigured(name string) *PreconditionChecker {
	if p.node.GetIntent("interface|"+name) != nil {
		p.errors = append(p.errors, util.NewPreconditionError(
			p.operation, p.resource, "interface must be unconfigured",
			fmt.Sprintf("interface '%s' has configuration of its own — unconfigure it first", name)))
	}
	return p
}

// RequireVLANExists checks that a VLAN exists by checking the intent DB.
func (p *PreconditionChecker) RequireVLANExists(id int) *PreconditionChecker {
	if p.node.GetIntent(fmt.Sprintf("vlan|%d", id)) == nil {
		p.errors = append(p.errors, util.NewPreconditionError(
			p.operation, p.resource, "VLAN must exist",
			fmt.Sprintf("VLAN %d not found - create it first", id)))
	}
	return p
}

// RequireVRFExists checks that a VRF exists by checking the intent DB.
func (p *PreconditionChecker) RequireVRFExists(name string) *PreconditionChecker {
	if p.node.GetIntent(fmt.Sprintf("vrf|%s", name)) == nil {
		p.errors = append(p.errors, util.NewPreconditionError(
			p.operation, p.resource, "VRF must exist",
			fmt.Sprintf("VRF '%s' not found - create it first", name)))
	}
	return p
}

// RequirePortChannelExists checks that a PortChannel exists by checking the intent DB.
func (p *PreconditionChecker) RequirePortChannelExists(name string) *PreconditionChecker {
	if p.node.GetIntent(fmt.Sprintf("portchannel|%s", name)) == nil {
		p.errors = append(p.errors, util.NewPreconditionError(
			p.operation, p.resource, "PortChannel must exist",
			fmt.Sprintf("PortChannel '%s' not found - create it first", name)))
	}
	return p
}

// RequirePortChannelNotExists checks that a PortChannel does not exist by checking the intent DB.
func (p *PreconditionChecker) RequirePortChannelNotExists(name string) *PreconditionChecker {
	if p.node.GetIntent(fmt.Sprintf("portchannel|%s", name)) != nil {
		p.errors = append(p.errors, util.NewPreconditionError(
			p.operation, p.resource, "PortChannel must not exist",
			fmt.Sprintf("PortChannel '%s' already exists", name)))
	}
	return p
}

// RequireVTEPConfigured checks that a VTEP is configured (for EVPN) against the
// projection (HasVTEP → VXLAN_TUNNEL present), the same node view /projection
// serves. The former source_ip-param proxy was wrong: the VTEP source is
// re-derived from the loopback at replay and correctly not persisted (§20), so a
// loopback-sourced node has a VTEP but no source_ip param. `evpn setup` is gone
// (absorbed into setup-device), so the hint names the real verb.
func (p *PreconditionChecker) RequireVTEPConfigured() *PreconditionChecker {
	if !p.node.configDB.HasVTEP() {
		p.errors = append(p.errors, util.NewPreconditionError(
			p.operation, p.resource, "VTEP must be configured",
			fmt.Sprintf("no VTEP found on %s — run 'newtron -D %s device setup', or set the node's loopback/VTEP source", p.node.Name(), p.node.Name())))
	}
	return p
}

// RequireBGPIdentity checks that the node's resolved spec gives BGP the identity
// it runs under: an underlay ASN and a router ID (the loopback address).
func (p *PreconditionChecker) RequireBGPIdentity() *PreconditionChecker {
	resolved := p.node.resolved
	if resolved == nil || resolved.UnderlayASN == 0 {
		p.errors = append(p.errors, util.NewPreconditionError(
			p.operation, p.resource, "underlay ASN is known",
			fmt.Sprintf("set underlay_asn in %s's node spec", p.node.Name())))
	}
	if resolved == nil || resolved.RouterID == "" {
		p.errors = append(p.errors, util.NewPreconditionError(
			p.operation, p.resource, "router ID is known",
			fmt.Sprintf("set loopback_ip in %s's node spec", p.node.Name())))
	}
	return p
}

// RequireEVPNPeerASNs checks that every EVPN overlay peer in the node's resolved
// spec has an ASN to peer with.
func (p *PreconditionChecker) RequireEVPNPeerASNs() *PreconditionChecker {
	resolved := p.node.resolved
	if resolved == nil {
		return p
	}
	for _, peerIP := range resolved.BGPNeighbors {
		if peerIP != resolved.LoopbackIP && resolved.BGPNeighborASNs[peerIP] == 0 {
			p.errors = append(p.errors, util.NewPreconditionError(
				p.operation, p.resource, "EVPN peer ASN is known",
				fmt.Sprintf("no ASN resolves for EVPN peer %s — set underlay_asn in its node spec", peerIP)))
		}
	}
	return p
}

// RequireACLTableExists checks that an ACL table exists by checking the intent DB.
func (p *PreconditionChecker) RequireACLTableExists(name string) *PreconditionChecker {
	if p.node.GetIntent(fmt.Sprintf("acl|%s", name)) == nil {
		p.errors = append(p.errors, util.NewPreconditionError(
			p.operation, p.resource, "ACL table must exist",
			fmt.Sprintf("ACL table '%s' not found - create it first", name)))
	}
	return p
}

// RequireACLRuleExists checks that an ACL table holds the named rule, by checking
// the intent DB.
func (p *PreconditionChecker) RequireACLRuleExists(tableName, ruleName string) *PreconditionChecker {
	if p.node.GetIntent(aclRuleKey(tableName, ruleName)) == nil {
		p.errors = append(p.errors, util.NewPreconditionError(
			p.operation, p.resource, "ACL rule must exist",
			fmt.Sprintf("ACL table '%s' has no rule '%s'", tableName, ruleName)))
	}
	return p
}

// RequireACLTableNotExists checks that an ACL table does not exist by checking the intent DB.
func (p *PreconditionChecker) RequireACLTableNotExists(name string) *PreconditionChecker {
	if p.node.GetIntent(fmt.Sprintf("acl|%s", name)) != nil {
		p.errors = append(p.errors, util.NewPreconditionError(
			p.operation, p.resource, "ACL table must not exist",
			fmt.Sprintf("ACL table '%s' already exists", name)))
	}
	return p
}

// RequireBGPPeerNotExists checks that no BGP neighbor with this IP is already
// configured. "Already peered" is a conflict with existing state, not a bad
// request — routing it through the checker maps it to 409 rather than the 500 a
// hand-rolled fmt.Errorf produced.
func (p *PreconditionChecker) RequireBGPPeerNotExists(neighborIP string) *PreconditionChecker {
	if p.node.BGPNeighborExists(neighborIP) {
		p.errors = append(p.errors, util.NewPreconditionError(
			p.operation, p.resource, "BGP peer must not exist",
			fmt.Sprintf("BGP peer %s already exists", neighborIP)))
	}
	return p
}

// Check runs a custom check
func (p *PreconditionChecker) Check(condition bool, precondition, details string) *PreconditionChecker {
	if !condition {
		p.errors = append(p.errors, util.NewPreconditionError(
			p.operation, p.resource, precondition, details))
	}
	return p
}

// Result returns nil if every check passed, else the refusals. Several are joined,
// not recast: each stays a precondition failure (409), never a malformed request.
func (p *PreconditionChecker) Result() error {
	return errors.Join(p.errors...)
}
