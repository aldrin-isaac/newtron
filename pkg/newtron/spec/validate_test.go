package spec

import (
	"errors"
	"testing"

	"github.com/aldrin-isaac/newtron/pkg/util"
)

// A routing block belongs only on an L3 service. The spec writers call
// ValidateConstraints on every service write, so this is the write-time half of
// the rule the loader enforces (TestLoader_ValidateAllServiceErrors).
func TestServiceSpec_RoutingIsL3Only(t *testing.T) {
	routing := &RoutingSpec{Protocol: RoutingProtocolBGP, PeerAS: PeerASRequest}
	for _, typ := range []string{ServiceTypeBridged, ServiceTypeEVPNBridged} {
		svc := &ServiceSpec{ServiceType: typ, MACVPN: "L2", Routing: routing}
		if err := svc.ValidateConstraints("SVC"); !errors.Is(err, util.ErrValidationFailed) {
			t.Errorf("%s with routing: err = %v; want a validation error", typ, err)
		}
	}
	for _, typ := range []string{ServiceTypeRouted, ServiceTypeIRB} {
		svc := &ServiceSpec{ServiceType: typ, Routing: routing}
		if err := svc.ValidateConstraints("SVC"); err != nil {
			t.Errorf("%s with routing: err = %v; want none", typ, err)
		}
	}
}
