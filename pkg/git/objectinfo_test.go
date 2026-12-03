package git_test

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/go-git/go-git/v6/plumbing"

	"github.com/mrueg/git-remote-oci/pkg/git"
)

// TestObjectSizesFromDeltifiedPack pins the sizes, types and existence answers
// read from object headers against git's own, in a pack where most objects are
// deltas. A delta's header holds the size of the delta, not of the object, so
// this is the case where reading a header instead of the whole object would go
// wrong if it were going to.
func TestObjectSizesFromDeltifiedPack(t *testing.T) {
	dir := t.TempDir()
	runGit(t, dir, "init", "-q")

	var lines []string
	for i := range 2000 {
		lines = append(lines, "line "+strconv.Itoa(i))
	}
	const pointerOID = "4d7a214614ab2935c943f9e0ff69d22eadbb8f32b1258daaa5e2ca24d17e2393"
	pointer := "version https://git-lfs.github.com/spec/v1\noid sha256:" + pointerOID + "\nsize 12345\n"
	if err := os.WriteFile(filepath.Join(dir, "model.bin"), []byte(pointer), 0o644); err != nil {
		t.Fatal(err)
	}
	for i := range 4 {
		lines[i*100] = "changed " + strconv.Itoa(i)
		if err := os.WriteFile(filepath.Join(dir, "big.txt"), []byte(strings.Join(lines, "\n")), 0o644); err != nil {
			t.Fatal(err)
		}
		runGit(t, dir, "add", ".")
		runGit(t, dir, "commit", "-q", "-m", "commit "+strconv.Itoa(i))
	}
	runGit(t, dir, "tag", "-a", "-m", "release", "v1")
	runGit(t, dir, "repack", "-adfq", "--depth=50", "--window=50")

	gitDir := filepath.Join(dir, ".git")
	packs, _ := filepath.Glob(filepath.Join(gitDir, "objects", "pack", "*.idx"))
	if len(packs) != 1 {
		t.Fatalf("expected one pack after repack, found %d", len(packs))
	}
	deltas := 0
	for _, line := range strings.Split(runGit(t, dir, "verify-pack", "-v", packs[0]), "\n") {
		// "<oid> <type> <size> <size-in-pack> <offset> <depth> <base>"
		if len(strings.Fields(line)) == 7 {
			deltas++
		}
	}
	if deltas == 0 {
		t.Fatal("the pack holds no deltas, so this test would not exercise anything")
	}

	want := map[string]int64{}
	for _, line := range strings.Split(runGit(t, dir, "cat-file", "--batch-all-objects", "--batch-check=%(objectname) %(objectsize)"), "\n") {
		oid, size, _ := strings.Cut(line, " ")
		n, err := strconv.ParseInt(size, 10, 64)
		if err != nil {
			t.Fatalf("cat-file line %q: %v", line, err)
		}
		want[oid] = n
	}

	repo, err := git.OpenRepositoryAt(gitDir)
	if err != nil {
		t.Fatal(err)
	}
	tag := plumbing.NewHash(runGit(t, dir, "rev-parse", "v1"))
	objects, err := repo.RevList(tag, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(objects) != len(want) {
		t.Fatalf("RevList from the tag found %d objects, git has %d", len(objects), len(want))
	}

	for _, entry := range repo.PackedObjectsOf(objects) {
		if entry.Size != want[entry.OID] {
			t.Errorf("PackedObjectsOf: %s has size %d, git says %d", entry.OID, entry.Size, want[entry.OID])
		}
	}

	store, err := git.OpenObjectStore(gitDir)
	if err != nil {
		t.Fatal(err)
	}
	const absent = "0123456789012345678901234567890123456789"
	oids := []string{absent}
	for oid := range want {
		oids = append(oids, oid)
	}
	sizes, missing := git.ObjectSizes(store, oids)
	if len(missing) != 1 || missing[0] != absent {
		t.Errorf("ObjectSizes reports missing %v, want only %s", missing, absent)
	}
	for oid, size := range want {
		if sizes[oid] != size {
			t.Errorf("ObjectSizes: %s has size %d, git says %d", oid, sizes[oid], size)
		}
	}

	if got := git.HasObjects(store, append(oids, "not-an-oid")); len(got) != 2 || got[0] != absent || got[1] != "not-an-oid" {
		t.Errorf("HasObjects reports missing %v, want [%s not-an-oid]", got, absent)
	}

	pointers, err := repo.ScanLFSPointersIn(objects)
	if err != nil {
		t.Fatal(err)
	}
	if len(pointers) != 1 || pointers[0].Oid != pointerOID {
		t.Errorf("ScanLFSPointersIn found %v, want the one pointer %s", pointers, pointerOID)
	}
}
