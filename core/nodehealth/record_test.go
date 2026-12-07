package nodehealth

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/Kaikei-e/LKAL"
	"github.com/Kaikei-e/LKAL/schema"
	"github.com/Kaikei-e/Nayutar/core/sim"
	"github.com/Kaikei-e/Nayutar/core/store"
	"github.com/Kaikei-e/Nayutar/core/store/keyspace"
)

func recordsEqual(a, b Record) bool {
	if a.Node != b.Node || a.ModRev != b.ModRev {
		return false
	}
	if (a.Cordon == nil) != (b.Cordon == nil) {
		return false
	}
	if a.Cordon != nil && *a.Cordon != *b.Cordon {
		return false
	}
	if len(a.Devices) != len(b.Devices) || len(a.Links) != len(b.Links) {
		return false
	}
	for k, v := range a.Devices {
		if bv, ok := b.Devices[k]; !ok || bv != v {
			return false
		}
	}
	for k, v := range a.Links {
		if bv, ok := b.Links[k]; !ok || bv != v {
			return false
		}
	}
	return true
}

func TestValidateDeviceIDAndSchemaAgreement(t *testing.T) {
	maxVendor := "a" + strings.Repeat("b", 248) // 249 + "/" + "c" + "=" + "0" = 253
	if len(maxVendor+"/c=0") != 253 {
		t.Fatalf("maxDeviceID len = %d, want 253", len(maxVendor+"/c=0"))
	}
	tooLong := maxVendor + "x/c=0" // 254

	cases := []struct {
		name    string
		id      string
		wantErr bool
	}{
		{"min-5-bytes", "a/b=0", false},
		{"nvidia-gpu", "nvidia.com/gpu=0", false},
		{"nvidia-mig", "nvidia.com/gpu=0:0", false},
		{"amd-gpu", "amd.com/gpu=card0", false},
		{"intel-gaudi", "intel.com/gaudi=accel0", false},
		{"upper-and-punct", "Vendor_1.Example-Com/Class_A.1-b=Dev_0:1.2-a", false},
		{"max-253-bytes", maxVendor + "/c=0", false},
		{"empty", "", true},
		{"4-bytes", "a/b=", true},
		{"too-long-254", tooLong, true},
		{"missing-slash", "nvidia.comgpu=0", true},
		{"missing-equals", "nvidia.com/gpu0", true},
		{"extra-slash", "nvidia.com/a/gpu=0", true},
		{"extra-equals", "nvidia.com/gpu=0=1", true},
		{"vendor-starts-digit", "1vendor.com/gpu=0", true},
		{"vendor-ends-dot", "vendor./gpu=0", true},
		{"vendor-ends-dash", "vendor-/gpu=0", true},
		{"vendor-ends-underscore", "vendor_/gpu=0", true},
		{"vendor-has-colon", "ven:dor/gpu=0", true},
		{"class-starts-digit", "nvidia.com/0gpu=0", true},
		{"class-ends-dash", "nvidia.com/gpu-=0", true},
		{"class-has-colon", "nvidia.com/gp:u=0", true},
		{"name-starts-dash", "nvidia.com/gpu=-0", true},
		{"name-ends-colon", "nvidia.com/gpu=0:", true},
		{"name-ends-dot", "nvidia.com/gpu=0.", true},
		{"name-has-space", "nvidia.com/gpu=0 1", true},
		{"non-ascii", "nvidia.com/gpu=é", true},
		{"control-char", "nvidia.com/gpu=0\n", true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateDeviceID(tc.id)
			if tc.wantErr {
				if !errors.Is(err, ErrInvalidInput) {
					t.Fatalf("ValidateDeviceID(%q) = %v, want ErrInvalidInput", tc.id, err)
				}
			} else if err != nil {
				t.Fatalf("ValidateDeviceID(%q) = %v, want nil", tc.id, err)
			}

			doc := lkal.Record{
				Fields: []lkal.Field{
					{
						Key: "devices",
						Value: lkal.Record{
							Fields: []lkal.Field{
								{
									Key: tc.id,
									Value: lkal.Record{
										Fields: []lkal.Field{
											{Key: "since", Value: lkal.Int(0)},
											{Key: "state", Value: lkal.Enum("healthy")},
										},
									},
								},
							},
						},
					},
				},
			}
			schemaErr := nodeHealthSchema.ValidateValue(doc)
			if (schemaErr != nil) != tc.wantErr {
				t.Fatalf("schema ValidateValue(%q) = %v, wantErr=%v", tc.id, schemaErr, tc.wantErr)
			}
		})
	}
}

func TestValidateLinkIDAndSchemaAgreement(t *testing.T) {
	maxKind := "a" + strings.Repeat("b", 29) + "0" // 31 bytes
	tooLongKind := maxKind + "x"                   // 32 bytes
	maxLink := "nic/" + strings.Repeat("a", 124)   // 4 + 124 = 128 bytes
	tooLongLink := maxLink + "x"                   // 129 bytes

	cases := []struct {
		name    string
		id      string
		wantErr bool
	}{
		{"min-3-bytes", "a/0", false},
		{"nvlink", "nvlink/gpu0-link3", false},
		{"infiniband", "infiniband/mlx5_0:1", false},
		{"roce", "roce/0", false},
		{"nic", "nic/eth0", false},
		{"pcie", "pcie/0000:01:00.0", false},
		{"cxl", "cxl/port-0", false},
		{"ualink", "ualink/0:1", false},
		{"max-kind-31", maxKind + "/0", false},
		{"max-len-128", maxLink, false},
		{"empty", "", true},
		{"2-bytes", "a/", true},
		{"kind-32", tooLongKind + "/0", true},
		{"len-129", tooLongLink, true},
		{"missing-slash", "niceth0", true},
		{"extra-slash", "nic/eth0/0", true},
		{"kind-starts-digit", "0nic/eth0", true},
		{"kind-uppercase", "NIC/eth0", true},
		{"kind-has-underscore", "nv_link/0", true},
		{"kind-has-dot", "nv.link/0", true},
		{"kind-ends-dash", "nic-/eth0", true},
		{"kind-starts-dash", "-nic/eth0", true},
		{"id-starts-dash", "nic/-eth0", true},
		{"id-ends-dash", "nic/eth0-", true},
		{"id-ends-colon", "nic/eth0:", true},
		{"id-has-equals", "nic/eth=0", true},
		{"id-has-space", "nic/eth 0", true},
		{"non-ascii", "nic/é", true},
		{"control-char", "nic/eth0\x00", true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateLinkID(tc.id)
			if tc.wantErr {
				if !errors.Is(err, ErrInvalidInput) {
					t.Fatalf("ValidateLinkID(%q) = %v, want ErrInvalidInput", tc.id, err)
				}
			} else if err != nil {
				t.Fatalf("ValidateLinkID(%q) = %v, want nil", tc.id, err)
			}

			doc := lkal.Record{
				Fields: []lkal.Field{
					{
						Key: "links",
						Value: lkal.Record{
							Fields: []lkal.Field{
								{
									Key: tc.id,
									Value: lkal.Record{
										Fields: []lkal.Field{
											{Key: "since", Value: lkal.Int(0)},
											{Key: "state", Value: lkal.Enum("healthy")},
										},
									},
								},
							},
						},
					},
				},
			}
			schemaErr := nodeHealthSchema.ValidateValue(doc)
			if (schemaErr != nil) != tc.wantErr {
				t.Fatalf("schema ValidateValue(%q) = %v, wantErr=%v", tc.id, schemaErr, tc.wantErr)
			}
		})
	}
}

func TestValidateReason(t *testing.T) {
	// 85 * 3-byte Japanese rune ("あ") + "a" = 256 bytes, 86 runes (<= 256 bytes & <= 256 runes).
	utf8_256 := strings.Repeat("あ", 85) + "a"
	if len(utf8_256) != 256 || utf8.RuneCountInString(utf8_256) != 86 {
		t.Fatalf("utf8_256 len=%d runes=%d", len(utf8_256), utf8.RuneCountInString(utf8_256))
	}
	// 85 * 3-byte rune + "aa" = 257 bytes, 87 runes (exceeds MaxReasonBytes even though runes <= 256).
	utf8_257 := strings.Repeat("あ", 85) + "aa"
	if len(utf8_257) != 257 || utf8.RuneCountInString(utf8_257) != 87 {
		t.Fatalf("utf8_257 len=%d runes=%d", len(utf8_257), utf8.RuneCountInString(utf8_257))
	}

	cases := []struct {
		name    string
		reason  string
		wantErr bool
	}{
		{"single-char", "x", false},
		{"with-spaces", "  GPU Xid 79 fallen off bus  ", false},
		{"ascii-256", strings.Repeat("a", 256), false},
		{"utf8-256-bytes", utf8_256, false},
		{"empty", "", true},
		{"single-space", " ", true},
		{"spaces-only", "     ", true},
		{"ascii-257", strings.Repeat("a", 257), true},
		{"utf8-257-bytes", utf8_257, true},
		{"nul-byte", "bad\x00reason", true},
		{"tab", "bad\treason", true},
		{"newline", "bad\nreason", true},
		{"cr", "bad\rreason", true},
		{"unit-sep-0x1f", "bad\x1freason", true},
		{"del-0x7f", "bad\x7freason", true},
		{"invalid-utf8", string([]byte{'a', 0xff, 'b'}), true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateReason(tc.reason)
			if tc.wantErr {
				if !errors.Is(err, ErrInvalidInput) {
					t.Fatalf("ValidateReason(%q) = %v, want ErrInvalidInput", tc.reason, err)
				}
			} else if err != nil {
				t.Fatalf("ValidateReason(%q) = %v, want nil", tc.reason, err)
			}
		})
	}
}

func TestRecordEncodeDecodeRoundTripAndGolden(t *testing.T) {
	tests := []struct {
		name string
		rec  Record
		want string
	}{
		{
			name: "cordon-only",
			rec: Record{
				Node:   "node-1",
				Cordon: &Cordon{Reason: "maintenance", Since: 1700000000000},
			},
			want: `{"$lkal":"0.1","cordon":{"reason":"maintenance","since":1700000000000}}`,
		},
		{
			name: "devices-sorted-with-and-without-reason",
			rec: Record{
				Node: "node-1",
				Devices: map[string]Entry{
					"nvidia.com/gpu=1": {State: StateFailed, Reason: "xid-79", Since: 2000},
					"nvidia.com/gpu=0": {State: StateHealthy, Since: 1000},
				},
			},
			want: `{"$lkal":"0.1","devices":{"nvidia.com/gpu=0":{"since":1000,"state":{"$enum":"healthy"}},"nvidia.com/gpu=1":{"reason":"xid-79","since":2000,"state":{"$enum":"failed"}}}}`,
		},
		{
			name: "links-only",
			rec: Record{
				Node: "node-1",
				Links: map[string]Entry{
					"nvlink/gpu0-link3": {State: StateDegraded, Reason: "crc-errors", Since: 3000},
				},
			},
			want: `{"$lkal":"0.1","links":{"nvlink/gpu0-link3":{"reason":"crc-errors","since":3000,"state":{"$enum":"degraded"}}}}`,
		},
		{
			name: "all-sections-max-since",
			rec: Record{
				Node:   "node-1.rack-a",
				Cordon: &Cordon{Reason: "drain", Since: maxSafeInt - 1},
				Devices: map[string]Entry{
					"amd.com/gpu=card0": {State: StateDegraded, Reason: "thermal", Since: 0},
				},
				Links: map[string]Entry{
					"infiniband/mlx5_0:1": {State: StateHealthy, Since: maxSafeInt - 1},
				},
			},
			want: `{"$lkal":"0.1","cordon":{"reason":"drain","since":9007199254740991},"devices":{"amd.com/gpu=card0":{"reason":"thermal","since":0,"state":{"$enum":"degraded"}}},"links":{"infiniband/mlx5_0:1":{"since":9007199254740991,"state":{"$enum":"healthy"}}}}`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			enc, err := encodeRecord(tc.rec)
			if err != nil {
				t.Fatalf("encodeRecord: %v", err)
			}
			if string(enc) != tc.want {
				t.Fatalf("encodeRecord = %s\nwant         = %s", enc, tc.want)
			}
			got, err := DecodeRecord(tc.rec.Node, enc, 42)
			if err != nil {
				t.Fatalf("DecodeRecord: %v", err)
			}
			wantRec := tc.rec
			wantRec.ModRev = 42
			if !recordsEqual(got, wantRec) {
				t.Fatalf("DecodeRecord = %+v, want %+v", got, wantRec)
			}
			reenc, err := encodeRecord(got)
			if err != nil || !bytes.Equal(reenc, enc) {
				t.Fatalf("re-encode mismatch: got=%q err=%v want=%q", reenc, err, enc)
			}
		})
	}
}

func TestRecordLimitsAtBoundaryAndOnePast(t *testing.T) {
	t.Run("MaxDevices256Vs257", func(t *testing.T) {
		devs := make(map[string]Entry, MaxDevices)
		for i := range MaxDevices {
			devs[fmt.Sprintf("nvidia.com/gpu=%03d", i)] = Entry{State: StateHealthy, Since: int64(i)}
		}
		rec := Record{Node: "n1", Devices: devs}
		enc, err := encodeRecord(rec)
		if err != nil {
			t.Fatalf("256 devices encode failed: %v", err)
		}
		dec, err := DecodeRecord("n1", enc, 1)
		if err != nil {
			t.Fatalf("256 devices decode failed: %v", err)
		}
		if len(dec.Devices) != MaxDevices {
			t.Fatalf("decoded devices = %d, want %d", len(dec.Devices), MaxDevices)
		}

		devs["nvidia.com/gpu=256"] = Entry{State: StateHealthy, Since: 256}
		if _, err := encodeRecord(rec); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("257 devices encode = %v, want ErrInvalidInput", err)
		}
	})

	t.Run("MaxLinks256Vs257", func(t *testing.T) {
		links := make(map[string]Entry, MaxLinks)
		for i := range MaxLinks {
			links[fmt.Sprintf("nvlink/link-%03d", i)] = Entry{State: StateHealthy, Since: int64(i)}
		}
		rec := Record{Node: "n1", Links: links}
		enc, err := encodeRecord(rec)
		if err != nil {
			t.Fatalf("256 links encode failed: %v", err)
		}
		dec, err := DecodeRecord("n1", enc, 1)
		if err != nil {
			t.Fatalf("256 links decode failed: %v", err)
		}
		if len(dec.Links) != MaxLinks {
			t.Fatalf("decoded links = %d, want %d", len(dec.Links), MaxLinks)
		}

		links["nvlink/link-256"] = Entry{State: StateHealthy, Since: 256}
		if _, err := encodeRecord(rec); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("257 links encode = %v, want ErrInvalidInput", err)
		}
	})

	t.Run("PerAreaBudgetsAndMaxRecordBytes", func(t *testing.T) {
		const envelopeOverhead = len(`{"$lkal":"0.1","cordon":,"devices":,"links":}`)
		if envelopeOverhead+MaxCordonBytes+MaxDevicesBytes+MaxLinksBytes > MaxRecordBytes {
			t.Fatalf("budgets exceed MaxRecordBytes: %d + %d + %d + %d > %d",
				envelopeOverhead, MaxCordonBytes, MaxDevicesBytes, MaxLinksBytes, MaxRecordBytes)
		}

		for _, reason := range []string{
			strings.Repeat("c", MaxReasonBytes),
			strings.Repeat(`"`, MaxReasonBytes),
			strings.Repeat(`\`, MaxReasonBytes),
			strings.Repeat("<", MaxReasonBytes),
			strings.Repeat("あ", 85) + "a",
		} {
			rec := Record{Node: "n1", Cordon: &Cordon{Reason: reason, Since: maxSafeInt - 1}}
			enc, err := encodeRecord(rec)
			if err != nil {
				t.Fatalf("maximal cordon (len=%d) failed: %v", len(reason), err)
			}
			cBytes, _, _, err := sectionEncodedSizes(enc)
			if err != nil {
				t.Fatalf("sectionEncodedSizes: %v", err)
			}
			if cBytes > MaxCordonBytes {
				t.Fatalf("maximal cordon size %d exceeds MaxCordonBytes %d", cBytes, MaxCordonBytes)
			}
		}

		// Build devices hitting exact MaxDevicesBytes, then +1 byte.
		devs := make(map[string]Entry, 120)
		reason200 := strings.Repeat("r", 200)
		for i := range MaxDevices {
			id := fmt.Sprintf("vendor.example.com/gpu=%03d-%s", i, strings.Repeat("d", 70))
			devs[id] = Entry{State: StateDegraded, Reason: reason200, Since: 1700000000000}
			enc, err := encodeRecord(Record{Node: "n1", Devices: devs})
			if errors.Is(err, ErrRecordTooLarge) {
				delete(devs, id)
				break
			}
			if err != nil {
				t.Fatalf("encode devices[%d]: %v", i, err)
			}
			_, dBytes, _, err := sectionEncodedSizes(enc)
			if err != nil {
				t.Fatal(err)
			}
			if dBytes > MaxDevicesBytes-300 {
				break
			}
		}
		// Pad with short entries until one pad entry with reason 1..MaxReasonBytes reaches exact MaxDevicesBytes.
		for padIdx := 0; ; padIdx++ {
			enc, err := encodeRecord(Record{Node: "n1", Devices: devs})
			if err != nil {
				t.Fatalf("pad devices[%d]: %v", padIdx, err)
			}
			_, dBytes, _, err := sectionEncodedSizes(enc)
			if err != nil {
				t.Fatal(err)
			}
			if MaxDevicesBytes-dBytes <= MaxReasonBytes+40 {
				break
			}
			devs[fmt.Sprintf("a/p=%03d", padIdx)] = Entry{State: StateHealthy, Since: 0}
		}
		padDevID := "a/b=0"
		devs[padDevID] = Entry{State: StateHealthy, Reason: "x", Since: 0}
		encPadDev, err := encodeRecord(Record{Node: "n1", Devices: devs})
		if err != nil {
			t.Fatalf("pad device encode: %v", err)
		}
		_, dPadBytes, _, err := sectionEncodedSizes(encPadDev)
		if err != nil {
			t.Fatal(err)
		}
		needDev := MaxDevicesBytes - dPadBytes + 1
		if needDev < 1 || needDev > MaxReasonBytes {
			t.Fatalf("computed device pad reason len %d out of 1..%d (pad=%d)", needDev, MaxReasonBytes, dPadBytes)
		}
		devs[padDevID] = Entry{State: StateHealthy, Reason: strings.Repeat("p", needDev), Since: 0}
		exactDevEnc, err := encodeRecord(Record{Node: "n1", Devices: devs})
		if err != nil {
			t.Fatalf("exact MaxDevicesBytes encode failed: %v", err)
		}
		_, gotDevBytes, _, err := sectionEncodedSizes(exactDevEnc)
		if err != nil || gotDevBytes != MaxDevicesBytes {
			t.Fatalf("exact devices size = %d (err=%v), want %d", gotDevBytes, err, MaxDevicesBytes)
		}
		if _, err := DecodeRecord("n1", exactDevEnc, 7); err != nil {
			t.Fatalf("DecodeRecord(exact MaxDevicesBytes) failed: %v", err)
		}

		// Grow devices by 1 byte -> MaxDevicesBytes+1 must fail encode and decode.
		overDevs := make(map[string]Entry, len(devs))
		for k, v := range devs {
			overDevs[k] = v
		}
		var overDevBytes []byte
		if needDev < MaxReasonBytes {
			overDevs[padDevID] = Entry{State: StateHealthy, Reason: strings.Repeat("p", needDev+1), Since: 0}
			overDevBytes = bytes.Replace(exactDevEnc, []byte(`"reason":"`+strings.Repeat("p", needDev)+`"`), []byte(`"reason":"`+strings.Repeat("p", needDev+1)+`"`), 1)
		} else {
			overDevs[padDevID] = Entry{State: StateHealthy, Reason: strings.Repeat("p", needDev), Since: 10}
			overDevBytes = bytes.Replace(exactDevEnc, []byte(`"since":0`), []byte(`"since":10`), 1)
		}
		if _, err := encodeRecord(Record{Node: "n1", Devices: overDevs}); !errors.Is(err, ErrRecordTooLarge) {
			t.Fatalf("encodeRecord(MaxDevicesBytes+1) = %v, want ErrRecordTooLarge", err)
		}
		if _, err := DecodeRecord("n1", overDevBytes, 7); !errors.Is(err, ErrCorruptRecord) {
			t.Fatalf("DecodeRecord(MaxDevicesBytes+1) = %v, want ErrCorruptRecord", err)
		}

		// Build links hitting exact MaxLinksBytes, then +1 byte.
		links := make(map[string]Entry, 120)
		for i := range MaxLinks {
			id := fmt.Sprintf("nvlink/gpu0-link-%03d-%s", i, strings.Repeat("l", 40))
			links[id] = Entry{State: StateDegraded, Reason: reason200, Since: 1700000000000}
			enc, err := encodeRecord(Record{Node: "n1", Links: links})
			if errors.Is(err, ErrRecordTooLarge) {
				delete(links, id)
				break
			}
			if err != nil {
				t.Fatalf("encode links[%d]: %v", i, err)
			}
			_, _, lBytes, err := sectionEncodedSizes(enc)
			if err != nil {
				t.Fatal(err)
			}
			if lBytes > MaxLinksBytes-300 {
				break
			}
		}
		for padIdx := 0; ; padIdx++ {
			enc, err := encodeRecord(Record{Node: "n1", Links: links})
			if err != nil {
				t.Fatalf("pad links[%d]: %v", padIdx, err)
			}
			_, _, lBytes, err := sectionEncodedSizes(enc)
			if err != nil {
				t.Fatal(err)
			}
			if MaxLinksBytes-lBytes <= MaxReasonBytes+40 {
				break
			}
			links[fmt.Sprintf("p/%03d", padIdx)] = Entry{State: StateHealthy, Since: 0}
		}
		padLinkID := "a/0"
		links[padLinkID] = Entry{State: StateHealthy, Reason: "x", Since: 0}
		encPadLink, err := encodeRecord(Record{Node: "n1", Links: links})
		if err != nil {
			t.Fatalf("pad link encode: %v", err)
		}
		_, _, lPadBytes, err := sectionEncodedSizes(encPadLink)
		if err != nil {
			t.Fatal(err)
		}
		needLink := MaxLinksBytes - lPadBytes + 1
		if needLink < 1 || needLink > MaxReasonBytes {
			t.Fatalf("computed link pad reason len %d out of 1..%d (pad=%d)", needLink, MaxReasonBytes, lPadBytes)
		}
		links[padLinkID] = Entry{State: StateHealthy, Reason: strings.Repeat("q", needLink), Since: 0}
		exactLinkEnc, err := encodeRecord(Record{Node: "n1", Links: links})
		if err != nil {
			t.Fatalf("exact MaxLinksBytes encode failed: %v", err)
		}
		_, _, gotLinkBytes, err := sectionEncodedSizes(exactLinkEnc)
		if err != nil || gotLinkBytes != MaxLinksBytes {
			t.Fatalf("exact links size = %d (err=%v), want %d", gotLinkBytes, err, MaxLinksBytes)
		}
		if _, err := DecodeRecord("n1", exactLinkEnc, 7); err != nil {
			t.Fatalf("DecodeRecord(exact MaxLinksBytes) failed: %v", err)
		}

		overLinks := make(map[string]Entry, len(links))
		for k, v := range links {
			overLinks[k] = v
		}
		var overLinkBytes []byte
		if needLink < MaxReasonBytes {
			overLinks[padLinkID] = Entry{State: StateHealthy, Reason: strings.Repeat("q", needLink+1), Since: 0}
			overLinkBytes = bytes.Replace(exactLinkEnc, []byte(`"reason":"`+strings.Repeat("q", needLink)+`"`), []byte(`"reason":"`+strings.Repeat("q", needLink+1)+`"`), 1)
		} else {
			overLinks[padLinkID] = Entry{State: StateHealthy, Reason: strings.Repeat("q", needLink), Since: 10}
			overLinkBytes = bytes.Replace(exactLinkEnc, []byte(`"since":0`), []byte(`"since":10`), 1)
		}
		if _, err := encodeRecord(Record{Node: "n1", Links: overLinks}); !errors.Is(err, ErrRecordTooLarge) {
			t.Fatalf("encodeRecord(MaxLinksBytes+1) = %v, want ErrRecordTooLarge", err)
		}
		if _, err := DecodeRecord("n1", overLinkBytes, 7); !errors.Is(err, ErrCorruptRecord) {
			t.Fatalf("DecodeRecord(MaxLinksBytes+1) = %v, want ErrCorruptRecord", err)
		}

		// Exact-budget devices + exact-budget links + maximal cordon must encode and decode within MaxRecordBytes.
		for _, reason := range []string{strings.Repeat(`"`, MaxReasonBytes), strings.Repeat("<", MaxReasonBytes)} {
			combined := Record{
				Node:    "n1",
				Cordon:  &Cordon{Reason: reason, Since: maxSafeInt - 1},
				Devices: devs,
				Links:   links,
			}
			enc, err := encodeRecord(combined)
			if err != nil {
				t.Fatalf("combined full-budget record failed: %v", err)
			}
			if len(enc) > MaxRecordBytes {
				t.Fatalf("combined full-budget record len %d exceeds MaxRecordBytes %d", len(enc), MaxRecordBytes)
			}
			if _, err := DecodeRecord("n1", enc, 9); err != nil {
				t.Fatalf("DecodeRecord(combined full-budget) failed: %v", err)
			}
		}

		// Outer MaxRecordBytes+1 check in DecodeRecord rejects oversized raw values.
		oversizedRaw := bytes.Repeat([]byte("a"), MaxRecordBytes+1)
		if _, err := DecodeRecord("n1", oversizedRaw, 7); !errors.Is(err, ErrCorruptRecord) {
			t.Fatalf("DecodeRecord(MaxRecordBytes+1) = %v, want ErrCorruptRecord", err)
		}
	})

	t.Run("EmptyRecordRejected", func(t *testing.T) {
		if _, err := encodeRecord(Record{Node: "n1"}); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("encodeRecord(empty) = %v, want ErrInvalidInput", err)
		}
		if _, err := DecodeRecord("n1", []byte(`{"$lkal":"0.1"}`), 1); !errors.Is(err, ErrCorruptRecord) {
			t.Fatalf("DecodeRecord(empty root) = %v, want ErrCorruptRecord", err)
		}
	})

	t.Run("SinceBoundaries", func(t *testing.T) {
		for _, good := range []int64{0, 1, maxSafeInt - 1} {
			if _, err := encodeRecord(Record{Node: "n1", Cordon: &Cordon{Reason: "ok", Since: good}}); err != nil {
				t.Fatalf("encodeRecord(since=%d) = %v, want nil", good, err)
			}
		}
		for _, bad := range []int64{-1, -100, maxSafeInt, maxSafeInt + 1} {
			if _, err := encodeRecord(Record{Node: "n1", Cordon: &Cordon{Reason: "ok", Since: bad}}); !errors.Is(err, ErrInvalidTime) {
				t.Fatalf("encodeRecord(since=%d) = %v, want ErrInvalidTime", bad, err)
			}
		}
	})
}

func TestDecodeRecordRejections(t *testing.T) {
	utf8_257 := strings.Repeat("あ", 85) + "aa"
	badValues := []struct {
		name string
		raw  string
	}{
		{"empty", ``},
		{"null", `null`},
		{"not-json", `not json`},
		{"empty-object", `{}`},
		{"empty-root", `{"$lkal":"0.1"}`},
		{"wrong-lkal", `{"$lkal":"0.2","cordon":{"reason":"m","since":0}}`},
		{"missing-lkal", `{"cordon":{"reason":"m","since":0}}`},
		{"unknown-top-field", `{"$lkal":"0.1","cordon":{"reason":"m","since":0},"extra":1}`},
		{"cordon-missing-reason", `{"$lkal":"0.1","cordon":{"since":0}}`},
		{"cordon-empty-reason", `{"$lkal":"0.1","cordon":{"reason":"","since":0}}`},
		{"cordon-space-reason", `{"$lkal":"0.1","cordon":{"reason":"   ","since":0}}`},
		{"cordon-ctrl-reason", `{"$lkal":"0.1","cordon":{"reason":"a\nb","since":0}}`},
		{"cordon-utf8-257-bytes", `{"$lkal":"0.1","cordon":{"reason":"` + utf8_257 + `","since":0}}`},
		{"cordon-missing-since", `{"$lkal":"0.1","cordon":{"reason":"m"}}`},
		{"cordon-negative-since", `{"$lkal":"0.1","cordon":{"reason":"m","since":-1}}`},
		{"cordon-overflow-since", `{"$lkal":"0.1","cordon":{"reason":"m","since":9007199254740992}}`},
		{"cordon-extra-field", `{"$lkal":"0.1","cordon":{"extra":1,"reason":"m","since":0}}`},
		{"empty-devices-map", `{"$lkal":"0.1","devices":{}}`},
		{"empty-links-map", `{"$lkal":"0.1","links":{}}`},
		{"unknown-state-enum", `{"$lkal":"0.1","devices":{"nvidia.com/gpu=0":{"since":0,"state":{"$enum":"unknown"}}}}`},
		{"empty-entry-reason", `{"$lkal":"0.1","devices":{"nvidia.com/gpu=0":{"reason":"","since":0,"state":{"$enum":"healthy"}}}}`},
		{"entry-utf8-257-bytes", `{"$lkal":"0.1","devices":{"nvidia.com/gpu=0":{"reason":"` + utf8_257 + `","since":0,"state":{"$enum":"degraded"}}}}`},
		{"bad-device-key", `{"$lkal":"0.1","devices":{"bad-key":{"since":0,"state":{"$enum":"healthy"}}}}`},
		{"bad-link-key", `{"$lkal":"0.1","links":{"NIC/eth0":{"since":0,"state":{"$enum":"healthy"}}}}`},
		{"whitespace-noncanonical", `{ "$lkal":"0.1","cordon":{"reason":"m","since":0}}`},
		{"wrong-top-order", `{"$lkal":"0.1","links":{"nic/eth0":{"since":0,"state":{"$enum":"healthy"}}},"cordon":{"reason":"m","since":0}}`},
		{"wrong-cordon-field-order", `{"$lkal":"0.1","cordon":{"since":0,"reason":"m"}}`},
		{"wrong-entry-field-order", `{"$lkal":"0.1","devices":{"nvidia.com/gpu=0":{"state":{"$enum":"healthy"},"since":0}}}`},
		{"unsorted-devices-keys", `{"$lkal":"0.1","devices":{"nvidia.com/gpu=1":{"since":0,"state":{"$enum":"healthy"}},"nvidia.com/gpu=0":{"since":0,"state":{"$enum":"healthy"}}}}`},
		{"unsorted-links-keys", `{"$lkal":"0.1","links":{"nic/eth1":{"since":0,"state":{"$enum":"healthy"}},"nic/eth0":{"since":0,"state":{"$enum":"healthy"}}}}`},
		{"trailing-garbage", `{"$lkal":"0.1","cordon":{"reason":"m","since":0}} {}`},
		{"duplicate-key", `{"$lkal":"0.1","$lkal":"0.1","cordon":{"reason":"m","since":0}}`},
	}

	for _, tc := range badValues {
		t.Run(tc.name, func(t *testing.T) {
			_, err := DecodeRecord("n1", []byte(tc.raw), 1)
			if !errors.Is(err, ErrCorruptRecord) {
				t.Fatalf("DecodeRecord(%q) = %v, want ErrCorruptRecord", tc.raw, err)
			}
			if !strings.Contains(err.Error(), "/sys/node-health/n1") {
				t.Fatalf("DecodeRecord error %q missing key context", err.Error())
			}
		})
	}

	if _, err := DecodeRecord("BAD", []byte(`{"$lkal":"0.1","cordon":{"reason":"m","since":0}}`), 1); !errors.Is(err, ErrInvalidInput) || !errors.Is(err, keyspace.ErrInvalid) {
		t.Fatalf("DecodeRecord(BAD) = %v, want ErrInvalidInput & keyspace.ErrInvalid", err)
	}
}

func requireRev(*store.Rev) {}

func TestRecordModRevIsStoreRev(t *testing.T) {
	var r Record
	requireRev(&r.ModRev)
}

func TestAreaBudgetIsolationProperty(t *testing.T) {
	states := []State{StateHealthy, StateDegraded, StateFailed}
	reasonAlphabet := []string{"a", `"`, `\`, "<", ">", "&", "あ"}
	makeReason := func(rng sim.Rand, allowEmpty bool) string {
		if allowEmpty && rng.Int64N(4) == 0 {
			return ""
		}
		target := 1 + int(rng.Int64N(MaxReasonBytes))
		ch := reasonAlphabet[rng.Int64N(int64(len(reasonAlphabet)))]
		n := target / len(ch)
		if n < 1 {
			n = 1
		}
		s := strings.Repeat(ch, n)
		if len(s) > MaxReasonBytes {
			s = s[:MaxReasonBytes]
		}
		return s
	}

	for seed := uint64(1); seed <= 12; seed++ {
		rng := sim.NewDetRand(seed)
		cur := Record{Node: "n1"}

		for step := range 120 {
			wall := int64(1000 + step)
			area := rng.Int64N(3)
			cand := cloneRecord(cur)
			var solo Record
			solo.Node = "n1"

			switch area {
			case 0: // cordon
				if rng.Int64N(4) == 0 {
					cand.Cordon = nil
				} else {
					c := &Cordon{Reason: makeReason(rng, false), Since: wall}
					cand.Cordon = c
					solo.Cordon = c
				}
			case 1: // devices
				if cand.Devices == nil {
					cand.Devices = make(map[string]Entry)
				}
				id := fmt.Sprintf("vendor.example.com/gpu=%03d-%s", rng.Int64N(180), strings.Repeat("d", int(rng.Int64N(40))))
				if rng.Int64N(5) == 0 {
					delete(cand.Devices, id)
				} else {
					cand.Devices[id] = Entry{
						State:  states[rng.Int64N(int64(len(states)))],
						Reason: makeReason(rng, true),
						Since:  wall,
					}
				}
				if len(cand.Devices) == 0 {
					cand.Devices = nil
				}
				solo.Devices = cand.Devices
			case 2: // links
				if cand.Links == nil {
					cand.Links = make(map[string]Entry)
				}
				id := fmt.Sprintf("nvlink/link-%03d-%s", rng.Int64N(180), strings.Repeat("l", int(rng.Int64N(30))))
				if rng.Int64N(5) == 0 {
					delete(cand.Links, id)
				} else {
					cand.Links[id] = Entry{
						State:  states[rng.Int64N(int64(len(states)))],
						Reason: makeReason(rng, true),
						Since:  wall,
					}
				}
				if len(cand.Links) == 0 {
					cand.Links = nil
				}
				solo.Links = cand.Links
			}

			var soloErr error
			if !solo.IsEmpty() {
				_, soloErr = encodeRecord(solo)
			}
			var combinedErr error
			if !cand.IsEmpty() {
				_, combinedErr = encodeRecord(cand)
			}
			if (soloErr == nil) != (combinedErr == nil) {
				t.Fatalf("seed=%d step=%d area=%d: area isolation violated: soloErr=%v combinedErr=%v",
					seed, step, area, soloErr, combinedErr)
			}
			if combinedErr == nil {
				cur = cand
				// A maximal cordon must always remain encodable regardless of devices/links state.
				withMaxCordon := cloneRecord(cur)
				withMaxCordon.Cordon = &Cordon{Reason: strings.Repeat("<", MaxReasonBytes), Since: maxSafeInt - 1}
				if _, err := encodeRecord(withMaxCordon); err != nil {
					t.Fatalf("seed=%d step=%d: maximal cordon failed after valid write: %v", seed, step, err)
				}
			} else if !errors.Is(combinedErr, ErrRecordTooLarge) && !errors.Is(combinedErr, ErrInvalidInput) {
				t.Fatalf("seed=%d step=%d: unexpected error: %v", seed, step, combinedErr)
			}
		}
	}
}

func TestNodeHealthAtLeastOneSectionSchemaRule(t *testing.T) {
	formatted, err := lkal.Format(nodeHealthSchemaBytes)
	if err != nil {
		t.Fatalf("lkal.Format(nodehealth.schema.lkal): %v", err)
	}
	if !bytes.Equal(nodeHealthSchemaBytes, formatted) {
		t.Fatalf("nodehealth.schema.lkal is not canonical:\n--- got ---\n%s\n--- want ---\n%s", nodeHealthSchemaBytes, formatted)
	}

	emptyRaw := []byte(`{"$lkal":"0.1"}`)
	f, err := lkal.FromJSON(emptyRaw)
	if err != nil {
		t.Fatalf("FromJSON(empty): %v", err)
	}
	err = nodeHealthSchema.Validate(f)
	var el *lkal.ErrorList
	if !errors.As(err, &el) || len(el.Errors) == 0 || el.Errors[0].Code != "L502" {
		t.Fatalf("nodeHealthSchema.Validate(empty) = %v, want L502", err)
	}

	_, err = encodeRecord(Record{Node: "n1"})
	if !errors.Is(err, ErrInvalidInput) || !strings.Contains(err.Error(), "L502") {
		t.Fatalf("encodeRecord(empty) = %v, want ErrInvalidInput containing L502", err)
	}

	_, err = DecodeRecord("n1", emptyRaw, 1)
	if !errors.Is(err, ErrCorruptRecord) || !strings.Contains(err.Error(), "L502") {
		t.Fatalf("DecodeRecord(empty) = %v, want ErrCorruptRecord containing L502", err)
	}

	validRecs := []Record{
		{Node: "n1", Cordon: &Cordon{Reason: "maint", Since: 1}},
		{Node: "n1", Devices: map[string]Entry{"nvidia.com/gpu=0": {State: StateHealthy, Since: 1}}},
		{Node: "n1", Links: map[string]Entry{"nic/eth0": {State: StateHealthy, Since: 1}}},
	}
	for i, rec := range validRecs {
		enc, err := encodeRecord(rec)
		if err != nil {
			t.Fatalf("encodeRecord(valid[%d]): %v", i, err)
		}
		if _, err := DecodeRecord("n1", enc, 1); err != nil {
			t.Fatalf("DecodeRecord(valid[%d]): %v", i, err)
		}
	}

	t.Run("mutation_control", func(t *testing.T) {
		const ruleLine = "  at-least-one \"section\" = [\"cordon\", \"devices\", \"links\"]\n"
		src := string(nodeHealthSchemaBytes)
		if !strings.Contains(src, ruleLine) {
			t.Fatalf("embedded nodehealth.schema.lkal missing %q", ruleLine)
		}
		mutated, err := schema.Compile("mutated-nodehealth.schema.lkal", []byte(strings.Replace(src, ruleLine, "", 1)))
		if err != nil {
			t.Fatalf("Compile mutated schema: %v", err)
		}
		if err := mutated.Validate(f); err != nil {
			t.Fatalf("mutated schema without at-least-one still rejected empty record: %v", err)
		}
	})
}
