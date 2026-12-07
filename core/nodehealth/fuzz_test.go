package nodehealth

import (
	"bytes"
	"errors"
	"testing"
)

func FuzzDecodeRecord(f *testing.F) {
	seeds := [][]byte{
		[]byte(`{"$lkal":"0.1","cordon":{"reason":"maintenance","since":1700000000000}}`),
		[]byte(`{"$lkal":"0.1","devices":{"nvidia.com/gpu=0":{"since":0,"state":{"$enum":"healthy"}}}}`),
		[]byte(`{"$lkal":"0.1","devices":{"nvidia.com/gpu=0:0":{"reason":"xid-79","since":9007199254740991,"state":{"$enum":"failed"}}}}`),
		[]byte(`{"$lkal":"0.1","links":{"nvlink/gpu0-link3":{"reason":"crc","since":123,"state":{"$enum":"degraded"}}}}`),
		[]byte(`{"$lkal":"0.1","cordon":{"reason":"drain","since":1},"devices":{"amd.com/gpu=card0":{"since":2,"state":{"$enum":"healthy"}}},"links":{"nic/eth0":{"since":3,"state":{"$enum":"failed"}}}}`),
		[]byte(`{"$lkal":"0.1"}`),
		[]byte(`{"$lkal":"0.1","devices":{}}`),
		[]byte(`{"$lkal":"0.1","links":{}}`),
		[]byte(`{ "$lkal":"0.1","cordon":{"reason":"m","since":0}}`),
		[]byte(`{"$lkal":"0.1","cordon":{"since":0,"reason":"m"}}`),
		[]byte(`{"$lkal":"0.1","cordon":{"reason":"   ","since":0}}`),
		[]byte(`{"$lkal":"0.1","devices":{"nvidia.com/gpu=0":{"since":0,"state":{"$enum":"unknown"}}}}`),
		[]byte(`{}`),
		[]byte(`null`),
		[]byte(``),
		{0xff, 0xfe, 0xfd},
	}
	for _, seed := range seeds {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		rec, err := DecodeRecord("node-1", data, 7)
		if err != nil {
			if !errors.Is(err, ErrCorruptRecord) {
				t.Fatalf("DecodeRecord error = %v, want ErrCorruptRecord", err)
			}
			return
		}
		if rec.IsEmpty() {
			t.Fatalf("DecodeRecord accepted empty record for %q", data)
		}
		got, err := encodeRecord(rec)
		if err != nil {
			t.Fatalf("encodeRecord(%+v) failed after DecodeRecord: %v", rec, err)
		}
		if !bytes.Equal(got, data) {
			t.Fatalf("re-encoded bytes = %q, want %q", got, data)
		}
	})
}
