package resource

import (
	"strings"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/Nayutar/core/resource/ownership"
	"github.com/Kaikei-e/Nayutar/core/resource/patch"
)

var stripDefaultedFn = stripDefaultedForRecomplete

func stripDefaultedForRecomplete(candidate, old lkal.Record, ownState ownership.State, exclude []ownership.Path) lkal.Record {
	if !hasSpecDefaulted(ownState) {
		return candidate
	}
	candSpecVal, ok := findValue(candidate, "spec")
	if !ok {
		return candidate
	}
	candSpec, ok := candSpecVal.(lkal.Record)
	if !ok {
		return candidate
	}
	oldSpecVal, ok := findValue(old, "spec")
	if !ok {
		return candidate
	}
	oldSpec, ok := oldSpecVal.(lkal.Record)
	if !ok {
		return candidate
	}
	strippedSpec, changed := stripSpecRecord(candSpec, oldSpec, ownership.Path{"spec"}, ownState, exclude)
	if !changed {
		return candidate
	}
	outFields := make([]lkal.Field, len(candidate.Fields))
	for i, fld := range candidate.Fields {
		if fld.Key == "spec" {
			outFields[i] = lkal.Field{Key: "spec", Value: strippedSpec}
			continue
		}
		outFields[i] = fld
	}
	return lkal.Record{Fields: outFields}
}

func hasSpecDefaulted(st ownership.State) bool {
	for k, e := range st.Entries {
		if e.State == ownership.StateDefaulted && strings.HasPrefix(k, "spec/") {
			return true
		}
	}
	return false
}

func stripSpecRecord(
	rec lkal.Record,
	oldSpec lkal.Record,
	prefix ownership.Path,
	ownState ownership.State,
	exclude []ownership.Path,
) (lkal.Record, bool) {
	changed := false
	var out []lkal.Field
	for i, fld := range rec.Fields {
		childPath := prefix.Append(fld.Key)
		if sub, isRec := fld.Value.(lkal.Record); isRec {
			strippedSub, subChanged := stripSpecRecord(sub, oldSpec, childPath, ownState, exclude)
			if subChanged {
				if !changed {
					changed = true
					out = make([]lkal.Field, i, len(rec.Fields))
					copy(out, rec.Fields[:i])
				}
				out = append(out, lkal.Field{Key: fld.Key, Value: strippedSub})
			} else if changed {
				out = append(out, fld)
			}
			continue
		}
		if shouldStripDefaultedLeaf(childPath, fld.Value, oldSpec, ownState, exclude) {
			if !changed {
				changed = true
				out = make([]lkal.Field, i, len(rec.Fields)-1)
				copy(out, rec.Fields[:i])
			}
			continue
		}
		if changed {
			out = append(out, fld)
		}
	}
	if !changed {
		return rec, false
	}
	return lkal.Record{Fields: out}, true
}

func shouldStripDefaultedLeaf(
	path ownership.Path,
	candVal lkal.Value,
	oldSpec lkal.Record,
	ownState ownership.State,
	exclude []ownership.Path,
) bool {
	entry, ok := ownState.Get(path)
	if !ok || entry.State != ownership.StateDefaulted {
		return false
	}
	for _, ex := range exclude {
		if path.Overlaps(ex) {
			return false
		}
	}
	oldVal, ok := lookupLeafInRecord(oldSpec, path[1:])
	if !ok {
		return false
	}
	return lkal.Equal(candVal, oldVal)
}

func lookupLeafInRecord(rec lkal.Record, relPath []string) (lkal.Value, bool) {
	cur := rec
	for i, seg := range relPath {
		val, ok := findValue(cur, seg)
		if !ok {
			return nil, false
		}
		if i == len(relPath)-1 {
			if _, isRec := val.(lkal.Record); isRec {
				return nil, false
			}
			return val, true
		}
		sub, ok := val.(lkal.Record)
		if !ok {
			return nil, false
		}
		cur = sub
	}
	return nil, false
}

func patchSetPaths(ops []patch.Op) []ownership.Path {
	var out []ownership.Path
	for _, op := range ops {
		if op.Kind != patch.OpSet {
			continue
		}
		segs, ok := patch.ParsePath(op.Path)
		if !ok || len(segs) == 0 || segs[0] != "spec" {
			continue
		}
		out = append(out, ownership.Path(segs))
	}
	return out
}

func restoreSpecFieldOrder(completed, reference lkal.Record) lkal.Record {
	compSpecVal, ok := findValue(completed, "spec")
	if !ok {
		return completed
	}
	compSpec, ok := compSpecVal.(lkal.Record)
	if !ok {
		return completed
	}
	refSpecVal, ok := findValue(reference, "spec")
	if !ok {
		return completed
	}
	refSpec, ok := refSpecVal.(lkal.Record)
	if !ok {
		return completed
	}
	reordered, changed := restoreRecordFieldOrder(compSpec, refSpec)
	if !changed {
		return completed
	}
	outFields := make([]lkal.Field, len(completed.Fields))
	for i, fld := range completed.Fields {
		if fld.Key == "spec" {
			outFields[i] = lkal.Field{Key: "spec", Value: reordered}
			continue
		}
		outFields[i] = fld
	}
	return lkal.Record{Fields: outFields}
}

func restoreRecordFieldOrder(comp, ref lkal.Record) (lkal.Record, bool) {
	if len(comp.Fields) == 0 || len(ref.Fields) == 0 {
		return comp, false
	}
	compIdx := make(map[string]int, len(comp.Fields))
	for i, fld := range comp.Fields {
		compIdx[fld.Key] = i
	}
	emitted := make([]bool, len(comp.Fields))
	out := make([]lkal.Field, 0, len(comp.Fields))
	changed := false
	for _, refFld := range ref.Fields {
		idx, ok := compIdx[refFld.Key]
		if !ok {
			continue
		}
		emitted[idx] = true
		compFld := comp.Fields[idx]
		val := compFld.Value
		if compSub, isCompRec := val.(lkal.Record); isCompRec {
			if refSub, isRefRec := refFld.Value.(lkal.Record); isRefRec {
				reorderedSub, subChanged := restoreRecordFieldOrder(compSub, refSub)
				if subChanged {
					val = reorderedSub
					changed = true
				}
			}
		}
		if len(out) != idx {
			changed = true
		}
		out = append(out, lkal.Field{Key: refFld.Key, Value: val})
	}
	for i, fld := range comp.Fields {
		if emitted[i] {
			continue
		}
		if len(out) != i {
			changed = true
		}
		out = append(out, fld)
	}
	if !changed {
		return comp, false
	}
	return lkal.Record{Fields: out}, true
}
