//go:build darwin

package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestPrivateSizeScanAndCloneLocations(t *testing.T) {
	root := t.TempDir()
	data := make([]byte, 256*1024)
	if _, err := rand.Read(data); err != nil {
		t.Fatal(err)
	}
	original := filepath.Join(root, "a-original")
	copyPath := filepath.Join(root, "b-clone")
	independent := filepath.Join(root, "z-independent-copy")
	mustWrite(t, original, data)
	if output, err := exec.Command("/bin/cp", "-c", original, copyPath).CombinedOutput(); err != nil {
		t.Fatalf("create APFS clone: %v: %s", err, output)
	}
	mustWrite(t, independent, data)
	hardLink := filepath.Join(root, "hard-link")
	mustWrite(t, hardLink, data)
	if err := os.Link(hardLink, filepath.Join(root, "other-hard-link")); err != nil {
		t.Fatal(err)
	}

	a := newApp()
	if err := scanTargets(context.Background(), fixtureReport(t, root), a.apply); err != nil {
		t.Fatal(err)
	}
	get := func(id uint32, metric string) (result struct {
		Node     Node
		Children []Node
		Top      []Node
		Clones   *clonePage
	}) {
		t.Helper()
		rec := httptest.NewRecorder()
		a.node(rec, url.Values{"id": {fmt.Sprint(id)}, "metric": {metric}})
		if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil || rec.Code != 200 {
			t.Fatalf("get node: %d %v", rec.Code, err)
		}
		return result
	}
	folder := get(1, "private")
	if folder.Node.PrivateMissing != 0 || folder.Node.PrivateBytes != int64(len(data)) {
		t.Fatalf("unexpected private folder total: %+v", folder.Node)
	}
	if folder.Children[0].Name != "z-independent-copy" || folder.Top[0].Name != "z-independent-copy" ||
		folder.Children[0].PrivateBytes != int64(len(data)) {
		t.Fatalf("independent copy should rank first: %+v", folder.Children)
	}
	allocated := get(1, "allocated")
	if allocated.Children[0].Name != "a-original" {
		t.Fatalf("allocated size should include cloned blocks: %+v", allocated.Children)
	}
	detail := get(allocated.Children[0].ID, "private")
	if detail.Node.PrivateMissing != 0 || detail.Node.PrivateBytes != 0 || detail.Node.CloneRefs != 2 ||
		detail.Clones == nil || detail.Clones.Total != 1 || detail.Clones.Locations[0].Path != copyPath {
		t.Fatalf("unexpected clone detail: %+v, %+v", detail.Node, detail.Clones)
	}
}
