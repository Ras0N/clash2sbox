package decode

import (
	"encoding/base64"
	"strings"
	"testing"
)

func TestNormalizeBase64List(t *testing.T) {
	plain := "ss://aaaa@host:1#a\nvmess://bbbb"
	enc := base64.StdEncoding.EncodeToString([]byte(plain))
	out, err := Normalize([]byte(enc))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "ss://") || !strings.Contains(out, "vmess://") {
		t.Fatalf("unexpected decode result: %q", out)
	}
}
