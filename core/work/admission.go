package work

import (
	"fmt"
	"slices"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/Nayutar/core/resource"
)

type admissionError struct {
	sentinel error
	path     string
	detail   string
}

func (e *admissionError) Error() string {
	return e.detail
}

func (e *admissionError) Unwrap() error {
	return e.sentinel
}

func (e *admissionError) ValidationPath() string {
	return e.path
}

// RegisterSpecValidators inserts the semantic admission spec validators for
// work.nayutar/unit and work.nayutar/workload into dst.
func RegisterSpecValidators(dst resource.SpecValidators) {
	if dst == nil {
		return
	}
	dst[QualifiedUnit] = ValidateUnitSpec
	dst[QualifiedWorkload] = ValidateWorkloadSpec
}

// SpecValidators returns a new resource.SpecValidators map for work resource kinds.
func SpecValidators() resource.SpecValidators {
	out := make(resource.SpecValidators, 2)
	RegisterSpecValidators(out)
	return out
}

// ValidateUnitSpec enforces semantic admission rules on a completed work.nayutar/unit spec:
// timeSliced container counts must not exceed maxClients, and every placement device
// allocation's forNode must match spec/placement/node.
func ValidateUnitSpec(spec lkal.Record) error {
	if devicesRec, ok := recordField(spec, "devices"); ok {
		if err := validateDevicesTimeSliced(devicesRec, "spec/devices"); err != nil {
			return err
		}
	}
	if placementRec, ok := recordField(spec, "placement"); ok {
		if err := validatePlacementDeviceNodes(placementRec); err != nil {
			return err
		}
	}
	return nil
}

// ValidateWorkloadSpec enforces semantic admission rules on a completed work.nayutar/workload spec:
// timeSliced container counts in spec/template/devices must not exceed maxClients.
func ValidateWorkloadSpec(spec lkal.Record) error {
	tmplRec, ok := recordField(spec, "template")
	if !ok {
		return nil
	}
	if devicesRec, ok := recordField(tmplRec, "devices"); ok {
		if err := validateDevicesTimeSliced(devicesRec, "spec/template/devices"); err != nil {
			return err
		}
	}
	return nil
}

func validateDevicesTimeSliced(devicesRec lkal.Record, basePath string) error {
	reqFields := sortedFields(devicesRec.Fields)
	for _, rf := range reqFields {
		reqRec, ok := rf.Value.(lkal.Record)
		if !ok {
			continue
		}
		tsRec, ok := recordField(reqRec, "timeSliced")
		if !ok {
			continue
		}
		maxClientsVal, hasMax := lookupField(tsRec, "maxClients")
		containersVal, hasContainers := lookupField(tsRec, "containers")
		if !hasMax || !hasContainers {
			continue
		}
		maxClients, okMax := maxClientsVal.(lkal.Int)
		containers, okList := containersVal.(lkal.List)
		if !okMax || !okList {
			continue
		}
		if int64(len(containers)) > int64(maxClients) {
			return &admissionError{
				sentinel: ErrInvalidDeviceSpec,
				path:     basePath + "/" + rf.Key + "/timeSliced/containers",
				detail:   fmt.Sprintf("timeSliced request %q lists %d containers, exceeding maxClients %d", rf.Key, len(containers), maxClients),
			}
		}
	}
	return nil
}

func validatePlacementDeviceNodes(placementRec lkal.Record) error {
	devicesRec, ok := recordField(placementRec, "devices")
	if !ok {
		return nil
	}
	nodeVal, _ := lookupField(placementRec, "node")
	nodeName, _ := nodeVal.(lkal.String)

	allocFields := sortedFields(devicesRec.Fields)
	for _, af := range allocFields {
		allocRec, ok := af.Value.(lkal.Record)
		if !ok {
			continue
		}
		forNodeVal, hasForNode := lookupField(allocRec, "forNode")
		forNode, okStr := forNodeVal.(lkal.String)
		if !hasForNode || !okStr || forNode != nodeName {
			return &admissionError{
				sentinel: ErrDeviceAllocationNodeMismatch,
				path:     "spec/placement/devices/" + af.Key + "/forNode",
				detail:   fmt.Sprintf("device allocation %q forNode %q does not match placement node %q", af.Key, string(forNode), string(nodeName)),
			}
		}
	}
	return nil
}

func lookupField(rec lkal.Record, key string) (lkal.Value, bool) {
	for _, f := range rec.Fields {
		if f.Key == key {
			return f.Value, true
		}
	}
	return nil, false
}

func sortedFields(fields []lkal.Field) []lkal.Field {
	out := slices.Clone(fields)
	slices.SortFunc(out, func(a, b lkal.Field) int {
		if a.Key < b.Key {
			return -1
		}
		if a.Key > b.Key {
			return 1
		}
		return 0
	})
	return out
}
