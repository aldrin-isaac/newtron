package node

import (
	"context"
	"fmt"
	"strings"

	"github.com/aldrin-isaac/newtron/pkg/newtron/device/sonic"
	"github.com/aldrin-isaac/newtron/pkg/util"
)

// ============================================================================
// Device Setup (consolidated baseline operation)
// ============================================================================

// SetupDeviceOpts holds the configuration for SetupDevice.
type SetupDeviceOpts struct {
	Fields   map[string]string   // device metadata fields (hostname, bgp_asn, etc.)
	SourceIP string              // VTEP source IP (optional; empty = skip VTEP setup)
	RR       *RouteReflectorOpts // route reflector config (optional; nil = skip)
}

// SetupDevice is the consolidated baseline operation that initializes a device
// for the fabric. It performs: metadata, loopback, BGP, VTEP (optional), and
// route reflector (optional). One intent record for the whole composite.
//
// The sub-operations (SetDeviceMetadata, ConfigureLoopback, ConfigureBGP,
// SetupVXLAN, ConfigureBGPOverlay, ConfigureRouteReflector) remain available as individual methods
// but do NOT write intent records — SetupDevice is the intent-producing entry point.
func (n *Node) SetupDevice(ctx context.Context, opts SetupDeviceOpts) (*ChangeSet, error) {
	// The overlay is set up when a VTEP source is given or resolves.
	overlay := opts.SourceIP != "" || (n.resolved != nil && n.resolved.VTEPSourceIP != "")

	// Check what the sub-operations need from the node spec before anything is
	// written, so a refusal leaves nothing behind — replay skips a refused intent
	// and keeps whatever it had already rendered.
	pc := n.precondition(sonic.OpSetupDevice, n.name).RequireBGPIdentity()
	if overlay {
		pc.RequireEVPNPeerASNs()
	}
	if err := pc.Result(); err != nil {
		return nil, err
	}

	cs := NewChangeSet(n.name, "device."+sonic.OpSetupDevice)

	// Intent record — captures the input params for reconstruction.
	//
	// These metadata fields (bgp_asn, hwsku, hostname, type) are
	// nodeSpec/platform-resolved, so the round-trip-completeness rule would
	// normally say "don't freeze them — re-resolve at replay." setup-device
	// freezes them on purpose, and this is NOT a violation to "fix":
	//
	//   - This is the root "device" intent. Baseline ops have no individual
	//     reverse (their collective reverse is Reconcile, §15), so the frozen
	//     values aren't a teardown self-sufficiency cache — they're simply the
	//     record of what was actuated as the device's foundation.
	//   - The values are foundational and can't be adopted by an in-place field
	//     edit. A changed bgp_asn requires a BGP restart (RCA-019) that drops
	//     every underlay+overlay session — i.e. it cascades to every child
	//     intent (VRFs, services, EVPN). The only way to apply a changed value
	//     is a re-provision (re-run setup-device), which rewrites these params
	//     by construction.
	//
	// So the freeze can't usefully drift: while a frozen value disagrees with
	// the nodeSpec, the frozen value is the correct record of what's actuated,
	// and closing the gap IS the re-provision that refreshes it. Re-resolving
	// here would buy nothing and would make replay depend on the nodeSpec
	// staying resolvable (the orphan fragility §20 avoids).
	intentParams := make(map[string]string)
	for k, v := range opts.Fields {
		intentParams[k] = v
	}
	if opts.SourceIP != "" {
		intentParams[sonic.FieldSourceIP] = opts.SourceIP
	}
	if opts.RR != nil {
		serializeRROpts(intentParams, opts.RR)
	}
	if err := n.writeIntent(cs, sonic.OpSetupDevice, "device", intentParams, nil); err != nil {
		return nil, err
	}

	// 1. Device metadata
	if len(opts.Fields) > 0 {
		mdCS, err := n.SetDeviceMetadata(ctx, opts.Fields)
		if err != nil {
			return nil, fmt.Errorf("set-device-metadata: %w", err)
		}
		cs.Merge(mdCS)
	}

	// 2. Loopback
	lbCS, err := n.ConfigureLoopback(ctx)
	if err != nil {
		return nil, fmt.Errorf("configure-loopback: %w", err)
	}
	cs.Merge(lbCS)

	// 3. BGP
	bgpCS, err := n.ConfigureBGP(ctx)
	if err != nil {
		return nil, fmt.Errorf("configure-bgp: %w", err)
	}
	cs.Merge(bgpCS)

	// 4. VXLAN + BGP overlay (optional — skip if no source IP and no resolved VTEP IP)
	if overlay {
		vxlanCS, err := n.SetupVXLAN(ctx, opts.SourceIP)
		if err != nil {
			return nil, fmt.Errorf("setup-vxlan: %w", err)
		}
		cs.Merge(vxlanCS)

		overlayCS, err := n.ConfigureBGPOverlay(ctx, opts.SourceIP)
		if err != nil {
			return nil, fmt.Errorf("configure-bgp-overlay: %w", err)
		}
		cs.Merge(overlayCS)
	}

	// 5. Route reflector (optional)
	if opts.RR != nil {
		rrCS, err := n.ConfigureRouteReflector(ctx, *opts.RR)
		if err != nil {
			return nil, fmt.Errorf("configure-route-reflector: %w", err)
		}
		cs.Merge(rrCS)
	}

	util.WithDevice(n.name).Infof("Device setup complete")
	return cs, nil
}

// serializeRROpts flattens RouteReflectorOpts into intent params.
// Peers are stored as comma-separated "ip:asn" pairs.
func serializeRROpts(params map[string]string, rr *RouteReflectorOpts) {
	if rr.ClusterID != "" {
		params["rr_cluster_id"] = rr.ClusterID
	}
	if rr.LocalASN > 0 {
		params["rr_local_asn"] = fmt.Sprintf("%d", rr.LocalASN)
	}
	if rr.RouterID != "" {
		params["rr_router_id"] = rr.RouterID
	}
	if rr.LocalAddr != "" {
		params["rr_local_addr"] = rr.LocalAddr
	}
	if len(rr.Clients) > 0 {
		parts := make([]string, len(rr.Clients))
		for i, c := range rr.Clients {
			parts[i] = fmt.Sprintf("%s:%d", c.IP, c.ASN)
		}
		params["rr_clients"] = strings.Join(parts, ",")
	}
	if len(rr.Peers) > 0 {
		parts := make([]string, len(rr.Peers))
		for i, p := range rr.Peers {
			parts[i] = fmt.Sprintf("%s:%d", p.IP, p.ASN)
		}
		params["rr_peers"] = strings.Join(parts, ",")
	}
}

// ============================================================================
// Loopback Configuration
// ============================================================================

// ConfigureLoopback creates the Loopback0 interface with the device's loopback IP.
// Reads the IP from the resolved nodeSpec — no vars indirection needed.
func (n *Node) ConfigureLoopback(ctx context.Context) (*ChangeSet, error) {
	loopbackIP := ""
	if n.resolved != nil {
		loopbackIP = n.resolved.LoopbackIP
	}
	if err := n.precondition("configure-loopback", "loopback").
		Check(loopbackIP != "", "loopback IP is known", fmt.Sprintf("set loopback_ip in %s's node spec", n.name)).
		Result(); err != nil {
		return nil, err
	}

	cs := NewChangeSet(n.name, "device.configure-loopback")

	cs.Adds(createLoopbackConfig(loopbackIP))

	if err := n.render(cs); err != nil {
		return nil, err
	}
	util.WithDevice(n.name).Infof("Configured Loopback0 with IP %s/32", loopbackIP)
	return cs, nil
}

// RemoveLoopback removes all Loopback0 entries from CONFIG_DB.
// Reverses ConfigureLoopback: deletes base entry and all IP sub-entries.
// Deterministic from device intent params (source_ip).
func (n *Node) RemoveLoopback(ctx context.Context) (*ChangeSet, error) {
	if err := n.precondition("remove-loopback", "loopback").Result(); err != nil {
		return nil, err
	}

	cs := NewChangeSet(n.name, "device.remove-loopback")

	// Determine loopback IP from device intent
	intent := n.GetIntent("device")
	if intent == nil {
		return cs, nil
	}
	sourceIP := intent.Params["source_ip"]
	if sourceIP == "" {
		sourceIP = n.resolved.LoopbackIP
	}

	cs.Deletes(deleteLoopbackConfig(sourceIP))

	if err := n.render(cs); err != nil {
		return nil, err
	}
	util.WithDevice(n.name).Infof("Removed Loopback0 configuration")
	return cs, nil
}
