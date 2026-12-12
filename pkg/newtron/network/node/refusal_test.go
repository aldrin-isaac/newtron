package node

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/aldrin-isaac/newtron/pkg/newtron/spec"
	"github.com/aldrin-isaac/newtron/pkg/util"
)

// TestRefusals_AreTyped pins the class of every refusal an operation makes, so the
// API answers with the right status (#538):
//
//   - a refusal from the current state — a record the device does not hold, a
//     record in the wrong state, or a spec value the operation needs and the node
//     lacks — is a precondition error (409);
//   - a refusal because a record is still in use is a conflict (409), a
//     different type, so a caller can tell "missing" from "in use"
//     (DESIGN_PRINCIPLES_NEWTRON §13);
//   - a request missing input it needs, or carrying a malformed value, is a
//     validation error (400).
//
// Each case returned a plain error (500) before.
func TestRefusals_AreTyped(t *testing.T) {
	ctx := context.Background()
	routed := &spec.ServiceSpec{ServiceType: spec.ServiceTypeRouted}
	bridged := &spec.ServiceSpec{ServiceType: spec.ServiceTypeBridged}
	irb := &spec.ServiceSpec{ServiceType: spec.ServiceTypeIRB}

	cases := []struct {
		name string
		want error
		run  func(t *testing.T, n *Node) error
	}{
		// Refusals from the current state.
		{"update a rule the ACL table lacks", util.ErrPreconditionFailed, func(t *testing.T, n *Node) error {
			must(t)(n.CreateACL(ctx, "EDGE_IN", ACLConfig{}))
			_, err := n.UpdateACLRule(ctx, "EDGE_IN", "NOPE", ACLRuleConfig{Priority: 10, Action: "FORWARD"})
			return err
		}},
		{"update an EVPN peer that does not exist", util.ErrPreconditionFailed, func(t *testing.T, n *Node) error {
			_, err := n.UpdateBGPEVPNPeer(ctx, "10.0.0.9", 65009, "", true)
			return err
		}},
		{"add an EVPN peer before the overlay is set up", util.ErrPreconditionFailed, func(t *testing.T, n *Node) error {
			_, err := n.AddBGPEVPNPeer(ctx, "10.0.0.9", 65009, "", true)
			return err
		}},
		{"update a static route that does not exist", util.ErrPreconditionFailed, func(t *testing.T, n *Node) error {
			_, err := n.UpdateStaticRoute(ctx, "default", "10.9.0.0/24", "10.0.0.2", 0)
			return err
		}},
		{"update an IRB that was never configured", util.ErrPreconditionFailed, func(t *testing.T, n *Node) error {
			must(t)(n.CreateVLAN(ctx, 100, VLANConfig{}))
			_, err := n.UpdateIRB(ctx, 100, IRBConfig{IPAddress: "10.1.100.1/24"})
			return err
		}},
		{"unbind an IP-VPN a service still routes in", util.ErrConflict, func(t *testing.T, n *Node) error {
			must(t)(n.SetupVXLAN(ctx, "10.0.0.1"))
			must(t)(n.CreateVRF(ctx, "Vrf_T", VRFConfig{}))
			n.SpecProvider.(*testSpecProvider).ipvpn["VPN"] = &spec.IPVPNSpec{L3VNI: 5000}
			must(t)(n.BindIPVPN(ctx, "VPN", "Vrf_T"))
			// A service binding records the VRF it routes in by name.
			n.configDB.NewtronIntent[bindingKey("Ethernet4")] = map[string]string{
				"operation": "apply-service", "state": "actuated", "vrf_name": "Vrf_T"}
			_, err := n.UnbindIPVPN(ctx, "VPN")
			return err
		}},
		{"delete a VLAN that has a member", util.ErrConflict, func(t *testing.T, n *Node) error {
			must(t)(n.CreateVLAN(ctx, 100, VLANConfig{}))
			i, _ := n.GetInterface("Ethernet0")
			must(t)(i.ConfigureInterface(ctx, InterfaceConfig{VLAN: 100}))
			_, err := n.DeleteVLAN(ctx, 100)
			return err
		}},
		{"delete a VRF that holds a static route", util.ErrConflict, func(t *testing.T, n *Node) error {
			must(t)(n.CreateVRF(ctx, "Vrf_T", VRFConfig{}))
			must(t)(n.AddStaticRoute(ctx, "Vrf_T", "10.9.0.0/24", "10.1.0.1", 0))
			_, err := n.DeleteVRF(ctx, "Vrf_T")
			return err
		}},
		{"create a LAG with a member that does not exist", util.ErrPreconditionFailed, func(t *testing.T, n *Node) error {
			_, err := n.CreatePortChannel(ctx, "PortChannel1", PortChannelConfig{Members: []string{"Ethernet99"}})
			return err
		}},
		{"create a LAG with a member of another LAG", util.ErrPreconditionFailed, func(t *testing.T, n *Node) error {
			must(t)(n.CreatePortChannel(ctx, "PortChannel1", PortChannelConfig{Members: []string{"Ethernet0"}}))
			_, err := n.CreatePortChannel(ctx, "PortChannel2", PortChannelConfig{Members: []string{"Ethernet0"}})
			return err
		}},
		{"create a LAG with a configured member", util.ErrPreconditionFailed, func(t *testing.T, n *Node) error {
			i, _ := n.GetInterface("Ethernet0")
			must(t)(i.SetProperty(ctx, "mtu", "9000"))
			_, err := n.CreatePortChannel(ctx, "PortChannel1", PortChannelConfig{Members: []string{"Ethernet0"}})
			return err
		}},
		{"add a configured port to a LAG", util.ErrPreconditionFailed, func(t *testing.T, n *Node) error {
			must(t)(n.CreatePortChannel(ctx, "PortChannel1", PortChannelConfig{}))
			i, _ := n.GetInterface("Ethernet0")
			must(t)(i.SetProperty(ctx, "mtu", "9000"))
			_, err := n.AddPortChannelMember(ctx, "PortChannel1", "Ethernet0")
			return err
		}},
		{"apply a second service", util.ErrPreconditionFailed, func(t *testing.T, n *Node) error {
			n.SpecProvider.(*testSpecProvider).services["R"] = routed
			i, _ := n.GetInterface("Ethernet0")
			must(t)(i.ApplyService(ctx, "R", ApplyServiceOpts{IPAddress: "10.1.0.0/31"}))
			_, err := i.ApplyService(ctx, "R", ApplyServiceOpts{IPAddress: "10.1.0.0/31"})
			return err
		}},
		{"apply an irb service on another VLAN's IRB", util.ErrPreconditionFailed, func(t *testing.T, n *Node) error {
			n.SpecProvider.(*testSpecProvider).services["I"] = irb
			must(t)(n.CreateVLAN(ctx, 200, VLANConfig{}))
			i, _ := n.GetInterface("Vlan200")
			_, err := i.ApplyService(ctx, "I", ApplyServiceOpts{VLAN: 100, IPAddress: "10.1.100.1/24"})
			return err
		}},
		{"apply a service on a LAG member", util.ErrPreconditionFailed, func(t *testing.T, n *Node) error {
			n.SpecProvider.(*testSpecProvider).services["R"] = routed
			must(t)(n.CreatePortChannel(ctx, "PortChannel1", PortChannelConfig{Members: []string{"Ethernet0"}}))
			i, _ := n.GetInterface("Ethernet0")
			_, err := i.ApplyService(ctx, "R", ApplyServiceOpts{IPAddress: "10.1.0.0/31"})
			return err
		}},
		{"refresh a service that is not applied", util.ErrPreconditionFailed, func(t *testing.T, n *Node) error {
			i, _ := n.GetInterface("Ethernet0")
			_, err := i.RefreshService(ctx)
			return err
		}},
		{"write a record whose parent is missing", util.ErrPreconditionFailed, func(t *testing.T, n *Node) error {
			n.configDB.DeleteEntry("NEWTRON_INTENT", "device")
			_, err := n.CreateVLAN(ctx, 100, VLANConfig{})
			return err
		}},
		{"remove BGP that is not configured", util.ErrPreconditionFailed, func(t *testing.T, n *Node) error {
			raw := newRawAbstractNode()
			*n = *raw
			_, err := n.RemoveBGPGlobals(ctx)
			return err
		}},
		{"configure the loopback with no loopback IP", util.ErrPreconditionFailed, func(t *testing.T, n *Node) error {
			n.resolved.LoopbackIP = ""
			_, err := n.ConfigureLoopback(ctx)
			return err
		}},
		{"set up VXLAN with no VTEP source", util.ErrPreconditionFailed, func(t *testing.T, n *Node) error {
			n.resolved.VTEPSourceIP = ""
			_, err := n.SetupVXLAN(ctx, "")
			return err
		}},
		{"configure BGP with no underlay ASN", util.ErrPreconditionFailed, func(t *testing.T, n *Node) error {
			n.resolved.UnderlayASN = 0
			_, err := n.ConfigureBGP(ctx)
			return err
		}},
		{"configure the overlay toward a peer with no ASN", util.ErrPreconditionFailed, func(t *testing.T, n *Node) error {
			n.resolved.BGPNeighbors = []string{"10.0.0.7"}
			_, err := n.ConfigureBGPOverlay(ctx, "10.0.0.1")
			return err
		}},

		// Requests missing input they need, or carrying a malformed value.
		{"route reflector without an ASN or cluster ID", util.ErrValidationFailed, func(t *testing.T, n *Node) error {
			_, err := n.ConfigureRouteReflector(ctx, RouteReflectorOpts{})
			return err
		}},
		{"routed service with a malformed IP", util.ErrValidationFailed, func(t *testing.T, n *Node) error {
			n.SpecProvider.(*testSpecProvider).services["R"] = routed
			i, _ := n.GetInterface("Ethernet0")
			_, err := i.ApplyService(ctx, "R", ApplyServiceOpts{IPAddress: "10.1.0.0"})
			return err
		}},
		{"bridged service with no VLAN", util.ErrValidationFailed, func(t *testing.T, n *Node) error {
			n.SpecProvider.(*testSpecProvider).services["B"] = bridged
			i, _ := n.GetInterface("Ethernet0")
			_, err := i.ApplyService(ctx, "B", ApplyServiceOpts{})
			return err
		}},
		{"irb service with no gateway address", util.ErrValidationFailed, func(t *testing.T, n *Node) error {
			n.SpecProvider.(*testSpecProvider).services["I"] = irb
			must(t)(n.CreateVLAN(ctx, 100, VLANConfig{}))
			i, _ := n.GetInterface("Vlan100")
			_, err := i.ApplyService(ctx, "I", ApplyServiceOpts{VLAN: 100})
			return err
		}},
		{"update an IRB to a malformed IP", util.ErrValidationFailed, func(t *testing.T, n *Node) error {
			must(t)(n.CreateVLAN(ctx, 100, VLANConfig{}))
			must(t)(n.ConfigureIRB(ctx, 100, IRBConfig{IPAddress: "10.1.100.1/24"}))
			_, err := n.UpdateIRB(ctx, 100, IRBConfig{IPAddress: "10.1.100.1"})
			return err
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			n := newTestAbstractNode()
			err := c.run(t, n)
			if !errors.Is(err, c.want) {
				t.Errorf("err = %v; want errors.Is(_, %v)", err, c.want)
			}
		})
	}
}

// must fails the test on a setup step's error.
func must(t *testing.T) func(*ChangeSet, error) {
	t.Helper()
	return func(_ *ChangeSet, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("setup: %v", err)
		}
	}
}

// A lookup of a VLAN, VRF, or LAG the device does not hold is a not-found, which
// the public layer reports as 404 (#538). It is in the precondition class — a
// missing resource, not one in use.
func TestDeviceReads_NotFound(t *testing.T) {
	n := newTestAbstractNode()
	_, vlanErr := n.GetVLAN(999)
	_, vrfErr := n.GetVRF("Vrf_NOPE")
	_, lagErr := n.GetPortChannel("PortChannel99")
	for name, err := range map[string]error{"VLAN": vlanErr, "VRF": vrfErr, "LAG": lagErr} {
		var nf *util.NotFoundError
		if !errors.As(err, &nf) || !errors.Is(err, util.ErrPreconditionFailed) {
			t.Errorf("%s: err = %v; want a *util.NotFoundError in the precondition class", name, err)
		}
	}
}

// A VRF's interfaces are the interface records that depend on it — a routed port
// and an IRB here — named by interface. A static route in the VRF is not an
// interface.
func TestGetVRF_InterfacesAreItsInterfaceRecords(t *testing.T) {
	ctx := context.Background()
	n := newTestAbstractNode()
	must(t)(n.CreateVRF(ctx, "Vrf_T", VRFConfig{}))
	i, _ := n.GetInterface("Ethernet0")
	must(t)(i.ConfigureInterface(ctx, InterfaceConfig{VRF: "Vrf_T", IP: "10.1.0.0/31"}))
	must(t)(n.CreateVLAN(ctx, 100, VLANConfig{}))
	must(t)(n.ConfigureIRB(ctx, 100, IRBConfig{VRF: "Vrf_T", IPAddress: "10.1.100.1/24"}))
	must(t)(n.AddStaticRoute(ctx, "Vrf_T", "10.9.0.0/24", "10.1.0.1", 0))

	info, err := n.GetVRF("Vrf_T")
	if err != nil {
		t.Fatalf("GetVRF: %v", err)
	}
	got := slices.Sorted(slices.Values(info.Interfaces))
	if want := []string{"Ethernet0", "Vlan100"}; !slices.Equal(got, want) {
		t.Errorf("Interfaces = %v, want %v", got, want)
	}
}

// SetupDevice checks what its sub-operations need from the node spec before it
// writes anything, so a refusal leaves no record behind. Replay skips a refused
// intent without undoing what it rendered, so a half-written device record would
// outlive the refusal.
func TestSetupDevice_RefusesBeforeWriting(t *testing.T) {
	n := newRawAbstractNode()
	n.resolved.UnderlayASN = 0
	_, err := n.SetupDevice(context.Background(), SetupDeviceOpts{})
	if !errors.Is(err, util.ErrPreconditionFailed) {
		t.Fatalf("err = %v; want a precondition refusal", err)
	}
	if n.GetIntent("device") != nil {
		t.Error("the refused setup-device left its device record in the projection")
	}
}
