package workbench

import "testing"

func TestSourceRepositoryLineCounts(t *testing.T) {
	r := sourceTestRepository(t)
	check := func(added, deleted int) {
		t.Helper()
		snapshot, err := r.fileStatus()
		if err != nil {
			t.Fatal(err)
		}
		a, d, err := r.lineCounts(snapshot.repositoryFiles())
		if err != nil || a != added || d != deleted {
			t.Fatalf("got +%d -%d, want +%d -%d: %v", a, d, added, deleted, err)
		}
	}
	sourceTestWrite(t, r, "binary.dat", "a\x00b\n")
	sourceTestWrite(t, r, "empty", "")
	check(0, 0)
	sourceTestWrite(t, r, "tracked.txt", "one\ntwo\nthree\n")
	sourceTestGit(t, r, "add", ".")
	sourceTestWrite(t, r, "tracked.txt", "one\ntwo\nthree\nfour\n")
	sourceTestWrite(t, r, "new file.txt", "\nlast")
	check(6, 0)
	sourceTestGit(t, r, "add", ".")
	sourceTestGit(t, r, "commit", "-m", "base")
	check(0, 0)
	sourceTestWrite(t, r, "tracked.txt", "one\nstaged\nthree\nfour\n")
	sourceTestGit(t, r, "add", "tracked.txt")
	sourceTestWrite(t, r, "tracked.txt", "one\nworking\nthree\nfour\n")
	check(1, 1)
	sourceTestGit(t, r, "rm", "new file.txt")
	sourceTestWrite(t, r, "binary.dat", "b\x00a\n")
	sourceTestWrite(t, r, "nested/added.txt", "hello\n\nworld\n")
	check(4, 3)
	sourceTestGit(t, r, "add", ".")
	check(4, 3)
}
