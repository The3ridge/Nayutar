package clustersim_test

import (
	"fmt"
	"strconv"
	"time"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/Nayutar/core/identity"
	"github.com/Kaikei-e/Nayutar/core/resource"
	"github.com/Kaikei-e/Nayutar/core/resource/ownership"
	"github.com/Kaikei-e/Nayutar/core/resource/patch"
	"github.com/Kaikei-e/Nayutar/core/resource/refs"
	"github.com/Kaikei-e/Nayutar/core/sim"
	"github.com/Kaikei-e/Nayutar/core/sim/clustersim"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
	"github.com/Kaikei-e/Nayutar/core/work"
)

func singleContainerTpl(image string) work.UnitTemplate {
	return work.UnitTemplate{
		Containers: map[string]work.ContainerSpec{
			"main": {Order: 10, Image: image},
		},
	}
}

func singleContainerUnitSpec(owner lkal.Ref, image string, placement *work.Placement) work.UnitSpec {
	return work.UnitSpecFromTemplate(owner, singleContainerTpl(image), nil, placement)
}

type ctrlAllowAllRefs struct{}

func (ctrlAllowAllRefs) Authorize(refs.Request) bool { return true }

var (
	ctrlAdmin     = clustersim.PrincipalAdmin
	ctrlWorkload  = clustersim.PrincipalWorkload
	ctrlPlacement = clustersim.PrincipalPlacement
)

func ctrlScopeResolver(p identity.Principal, obj keyspace.Object) (ownership.ActorID, ownership.Scope, error) {
	return clustersim.ControllerScopeResolver(p, obj)
}

type ctrlInstantClock struct {
	now time.Time
	q   *sim.Queue
}

func (c *ctrlInstantClock) Now() time.Time { return c.now }

func (c *ctrlInstantClock) After(d time.Duration) <-chan time.Time {
	if c.q != nil {
		c.q.Record("clock-wait", strconv.FormatInt(d.Nanoseconds(), 10))
	}
	c.now = c.now.Add(d)
	ch := make(chan time.Time, 1)
	ch <- c.now
	return ch
}

func (c *ctrlInstantClock) NewTimer(d time.Duration) sim.Timer {
	return ctrlInstantTimer{ch: c.After(d)}
}

type ctrlInstantTimer struct{ ch <-chan time.Time }

func (t ctrlInstantTimer) C() <-chan time.Time      { return t.ch }
func (t ctrlInstantTimer) Stop() bool               { return true }
func (t ctrlInstantTimer) Reset(time.Duration) bool { return false }

func encodeRecordTrace(rec lkal.Record) string {
	b, err := resource.Encode(rec)
	if err != nil {
		return "encode-err:" + err.Error()
	}
	return string(b)
}

func encodePatchOpsTrace(ops []patch.Op) string {
	parts := make([]string, len(ops))
	for i, op := range ops {
		val := ""
		if op.Value != nil {
			f, err := lkal.FromJSON([]byte(`{"$lkal":"0.1"}`))
			if err != nil {
				val = "fromjson-err:" + err.Error()
			} else if err := f.Set("v", op.Value); err != nil {
				val = "set-err:" + err.Error()
			} else if raw, err := lkal.ToJSON(f, false); err != nil {
				val = "encode-err:" + err.Error()
			} else {
				val = string(raw)
			}
		}
		parts[i] = fmt.Sprintf("%d:%s=%s", op.Kind, op.Path, val)
	}
	return fmt.Sprintf("%v", parts)
}
