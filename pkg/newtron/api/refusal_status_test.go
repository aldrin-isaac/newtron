package api

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/aldrin-isaac/newtron/pkg/util"
)

// TestStatusOfRefusalTypes pins how each internal refusal type maps, wrapped as
// the operations wrap them: a not-found is 404 even though it is also in the
// precondition class; precondition and conflict are both 409; validation is 400.
func TestStatusOfRefusalTypes(t *testing.T) {
	for _, c := range []struct {
		err  error
		want int
	}{
		{&util.NotFoundError{Resource: "VLAN", Name: "999"}, http.StatusNotFound},
		{util.NewPreconditionError("op", "res", "VLAN must exist", ""), http.StatusConflict},
		{&util.ConflictError{Resource: "vlan", Name: "100", References: []string{"interface|Ethernet0|vlan|100"}}, http.StatusConflict},
		{util.NewValidationError("bad"), http.StatusBadRequest},
	} {
		wrapped := fmt.Errorf("op on Ethernet0: %w", c.err)
		if got := httpStatusFromError(wrapped); got != c.want {
			t.Errorf("%T: status %d, want %d", c.err, got, c.want)
		}
	}
}

// TestRefusalStatus pins the status a client sees for each kind of failure,
// end to end through the handlers and httpStatusFromError:
//
//   - a resource the URL names that does not exist is 404 — read or write;
//   - a write the current state refuses, including one that targets a record
//     the device does not hold, is 409;
//   - a request missing input it needs is 400.
//
// Each case answered 500 before these refusals were typed (#538), except the
// unknown interface, which answered 409.
func TestRefusalStatus(t *testing.T) {
	s := NewServer(Config{})
	if err := s.RegisterNetwork("default", copyTestSpecDir(t)); err != nil {
		t.Fatalf("RegisterNetwork: %v", err)
	}
	t.Cleanup(func() { _ = s.Stop(t.Context()) })

	const node = "/newtron/v1/networks/default/nodes/switch1/"
	const topo = "?mode=topology"

	// State the refusals below run against: VLAN 100 with a member, an ACL
	// with no rules, a VRF holding a static route.
	for _, step := range []struct {
		path string
		body any
	}{
		{"create-vlan", map[string]any{"id": 100}},
		{"interfaces/Ethernet0/configure-interface", map[string]any{"vlan_id": 100}},
		{"create-acl", map[string]any{"name": "EDGE_IN", "type": "L3", "stage": "ingress"}},
		{"create-vrf", map[string]any{"name": "Vrf_T"}},
		{"add-static-route", map[string]any{"vrf": "Vrf_T", "prefix": "10.9.0.0/24", "nexthop": "10.0.0.1"}},
	} {
		w := httpPostJSON(t, s, node+step.path+topo, step.body)
		if w.Code >= 300 {
			t.Fatalf("setup %s: status %d; body: %s", step.path, w.Code, w.Body.String())
		}
	}

	reads := []struct{ name, path string }{
		{"unknown VLAN", "vlans/999"},
		{"unknown VRF", "vrfs/Vrf_NOPE"},
		{"unknown LAG", "lags/PortChannel99"},
		{"unknown interface", "interfaces/Ethernet999"},
		{"binding of an unknown interface", "interfaces/Ethernet999/binding"},
	}
	for _, c := range reads {
		t.Run("read "+c.name, func(t *testing.T) {
			w := httpDo(t, s, http.MethodGet, node+c.path+topo)
			if w.Code != http.StatusNotFound {
				t.Errorf("GET %s: status %d, want 404; body: %s", c.path, w.Code, w.Body.String())
			}
		})
	}

	writes := []struct {
		name string
		path string
		body any
		want int
	}{
		{"delete a VLAN that has a member", "delete-vlan", map[string]any{"id": 100}, http.StatusConflict},
		{"delete a VRF that holds a route", "delete-vrf", map[string]any{"name": "Vrf_T"}, http.StatusConflict},
		{"remove an ACL rule the table lacks", "remove-acl-rule", map[string]any{"acl": "EDGE_IN", "rule": "NOPE"}, http.StatusConflict},
		{"unbind an IP-VPN that is not bound", "unbind-ipvpn", map[string]any{"ipvpn": "NOPE"}, http.StatusConflict},
		{"unbind a MAC-VPN that is not bound", "unbind-macvpn", map[string]any{"vlan_id": 100}, http.StatusConflict},
		{"unconfigure an IRB that does not exist", "unconfigure-irb", map[string]any{"vlan_id": 100}, http.StatusConflict},
		{"remove a service that is not applied", "interfaces/Ethernet4/remove-service", map[string]any{}, http.StatusConflict},
		{"write to an unknown interface", "interfaces/Ethernet999/apply-service", map[string]any{"service": "TRANSIT", "ip_address": "10.1.0.0/31", "peer_as": 65002}, http.StatusNotFound},
		{"apply a routed service without an IP", "interfaces/Ethernet4/apply-service", map[string]any{"service": "TRANSIT", "peer_as": 65002}, http.StatusBadRequest},
	}
	for _, c := range writes {
		t.Run(c.name, func(t *testing.T) {
			w := httpPostJSON(t, s, node+c.path+topo, c.body)
			if w.Code != c.want {
				t.Errorf("POST %s: status %d, want %d; body: %s", c.path, w.Code, c.want, w.Body.String())
			}
		})
	}
}
