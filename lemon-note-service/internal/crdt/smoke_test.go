package crdt

import "testing"

func TestSmoke(t *testing.T) {
	in := `{"type":"bulletList","attrs":{"id":"b1"},"content":[{"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":"hello "},{"type":"text","text":"world","marks":[{"type":"bold"}]}]}]},{"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":"two"}]},{"type":"bulletList","content":[{"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":"nested"}]}]}]}]}]}`
	d, err := FromPM([]byte(in))
	if err != nil {
		t.Fatal(err)
	}
	out, err := d.Materialize()
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%s", out)
	dl, err := d.ApplyJSON("abcdefghij", out)
	t.Logf("noop delta len %d err %v", len(dl), err)
	dl, err = d.ApplyText("abcdefghij", 0, 11, 11, "!")
	t.Logf("text delta len %d err %v", len(dl), err)
	out, _ = d.Materialize()
	t.Logf("%s", out)
	e := d.Encode()
	d2, err := Decode(e)
	if err != nil {
		t.Fatal(err)
	}
	out2, _ := d2.Materialize()
	if string(out2) != string(out) {
		t.Fatalf("decode mismatch\n%s\n%s", out, out2)
	}
	t.Logf("encoded %d bytes, json %d", len(e), len(out))
}
