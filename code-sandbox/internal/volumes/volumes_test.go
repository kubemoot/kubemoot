package volumes

import (
	"reflect"
	"strings"
	"testing"
)

const legacy = "/artifacts"

func TestUnlistedWorkspaceMounts(t *testing.T) {
	info := `1 0 0:1 / / rw - overlay overlay rw
2 1 0:2 / /kubemoot/workspace rw - tmpfs tmpfs rw
3 1 0:3 / /artifacts rw - tmpfs tmpfs rw
4 1 0:4 / /data/workspace rw - tmpfs tmpfs rw
5 1 0:5 / /mnt/my\040data/artifacts rw - tmpfs tmpfs rw
6 1 0:6 / /workspace rw - tmpfs tmpfs rw
7 1 0:7 / /proc rw - proc proc rw
`
	got := Unlisted(strings.NewReader(info), []string{"/kubemoot/workspace", legacy})
	want := []string{"/data/workspace", "/mnt/my data/artifacts"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	if got := Unlisted(strings.NewReader(info), append([]string{"/data/workspace", "/mnt/my data/artifacts", legacy},
		"/kubemoot/workspace")); len(got) != 0 {
		t.Fatalf("listed mounts are fine: %v", got)
	}
}
