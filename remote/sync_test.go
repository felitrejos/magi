package main

import (
	"crypto/rand"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/felitrejos/magi/remote/internal/sh"
)

func TestHandoffReproducesCommitsStagingAndTheWorkingTreeAndARetryIsAccepted(t *testing.T) {
	f := newFixture(t)
	f.messUp(f.local)
	for _, attempt := range []string{"first", "retry"} {
		if err := sendGit(f.machine(), f.remoteHost(), f.workspace(f.local), f.remote, "apply"); err != nil {
			t.Fatalf("%s: %v", attempt, err)
		}
		if got, want := f.git(f.remote, "rev-parse", "HEAD"), f.git(f.local, "rev-parse", "HEAD"); got != want {
			t.Errorf("%s: HEAD = %s, want %s", attempt, got, want)
		}
		if got, want := f.git(f.remote, "status", "--porcelain"), f.git(f.local, "status", "--porcelain"); got != want {
			t.Errorf("%s: status on the host:\n%s\nwant:\n%s", attempt, got, want)
		}
		for _, name := range []string{"edited.txt", "new-staged.txt", "dir with space/untracked.bin", ".env", "gone.txt"} {
			if got, want := f.read(f.remote, name), f.read(f.local, name); got != want {
				t.Errorf("%s: %s = %q, want %q", attempt, name, got, want)
			}
		}
	}
	if got := f.read(f.remote, "node_modules/pkg/.env"); got != "<missing>" {
		t.Errorf("a .env inside node_modules was copied: %q", got)
	}
}

func TestSessionCannotComeBackOverWorkDoneAfterLeaving(t *testing.T) {
	f := newFixture(t)
	f.messUp(f.local)
	out := f.workspace(f.local)
	must(t, sendGit(f.machine(), f.remoteHost(), out, f.remote, "apply"))
	must(t, park(f.machine(), out.Root, out))
	f.write(f.local, "written-after.txt", "keep me")
	err := sendGit(f.machine(), f.remoteHost(), f.workspace(f.remote), f.local, "apply")
	if err == nil || !strings.Contains(err.Error(), "uncommitted changes") {
		t.Fatalf("err = %v, want a refusal", err)
	}
	if got := f.read(f.local, "written-after.txt"); got != "keep me" {
		t.Errorf("a file written on the laptop after the handoff was removed: %q", got)
	}
}

func TestIgnoredOrHiddenFilesOnTheHostAreNotOverwritten(t *testing.T) {
	odd := `say "hi".md`
	for _, c := range []struct {
		name, file, want string
		setup            func(f *fixture)
	}{
		{"ignored", odd, "would be overwritten", func(f *fixture) {
			f.write(f.remote, ".git/info/exclude", "*.md\n")
			f.write(f.local, odd, "laptop notes")
		}},
		{"untracked but hidden from status", "committed.txt", "uncommitted changes", func(f *fixture) {
			f.git(f.remote, "config", "status.showUntrackedFiles", "no")
			f.messUp(f.local)
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			c.setup(f)
			f.write(f.remote, c.file, "host only")
			err := sendGit(f.machine(), f.remoteHost(), f.workspace(f.local), f.remote, "apply")
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v, want a refusal", err)
			}
			if strings.Contains(err.Error(), "exit status") {
				t.Errorf("the refusal carries shell noise: %q", err)
			}
			if got := f.read(f.remote, c.file); got != "host only" {
				t.Errorf("host-only file was overwritten: %q", got)
			}
		})
	}
}

func TestReadWorkspaceRefusesWhatItCantSnapshot(t *testing.T) {
	for _, c := range []struct {
		name, want, notWant string
		setup               func(f *fixture)
	}{
		{"a merge in progress", "in progress", "", func(f *fixture) {
			f.git(f.local, "checkout", "-q", "-b", "side")
			f.write(f.local, "side.txt", "side")
			f.git(f.local, "add", "side.txt")
			f.git(f.local, "commit", "-q", "-m", "side")
			f.git(f.local, "checkout", "-q", "main")
			f.git(f.local, "merge", "--no-commit", "--no-ff", "-q", "side")
		}},
		{"edits hidden by assume-unchanged or skip-worktree", "edited.txt\nkept.txt", "gone.txt", func(f *fixture) {
			f.git(f.local, "update-index", "--assume-unchanged", "kept.txt")
			f.git(f.local, "update-index", "--skip-worktree", "edited.txt", "gone.txt")
			f.write(f.local, "kept.txt", "edited under assume-unchanged")
			f.write(f.local, "edited.txt", "edited under skip-worktree")
			must(f.t, os.Remove(filepath.Join(f.local, "gone.txt")))
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			c.setup(f)
			_, err := readWorkspace(f.machine(), f.local, nil, nil)
			if err == nil || !strings.Contains(err.Error(), c.want) || c.notWant != "" && strings.Contains(err.Error(), c.notWant) {
				t.Fatalf("err = %v, want a refusal naming %q", err, c.want)
			}
		})
	}
}

func TestASameSizeEditMadeInTheSameSecondAsTheIndexIsInTheSnapshot(t *testing.T) {
	f := newFixture(t)
	f.git(f.local, "config", "core.trustctime", "false")
	edited, index := filepath.Join(f.local, "edited.txt"), filepath.Join(f.local, ".git", "index")
	then := time.Now().Add(-time.Hour).Truncate(time.Second)
	must(t, os.Chtimes(edited, then, then))
	f.git(f.local, "update-index", "--refresh")
	f.write(f.local, "edited.txt", "v2")
	for _, path := range []string{edited, index} {
		must(t, os.Chtimes(path, then, then))
	}
	ws := f.workspace(f.local)
	if got := f.git(f.local, "show", ws.Git.Worktree+":edited.txt"); got != "v2" || ws.Changed != 1 {
		t.Errorf("snapshot has %q and %d changed files, want the edit", got, ws.Changed)
	}
}

func TestHandoffRefusesADivergedBranchWithoutRunningItsName(t *testing.T) {
	f := newFixture(t)
	branch := `x";touch${IFS}PWNED;"y`
	f.git(f.local, "check-ref-format", "--branch", branch)
	f.git(f.local, "checkout", "-q", "-b", branch)
	f.git(f.remote, "checkout", "-q", "-b", branch)
	f.write(f.remote, "host.txt", "host commit")
	f.git(f.remote, "add", "host.txt")
	f.git(f.remote, "commit", "-q", "-m", "host only")

	err := sendGit(f.machine(), f.remoteHost(), f.workspace(f.local), f.remote, "apply")
	if err == nil || !strings.Contains(err.Error(), "has commits this machine does not") {
		t.Fatalf("err = %v, want divergence refusal", err)
	}
	for _, dir := range []string{f.remote, f.local, f.home} {
		if _, err := os.Stat(filepath.Join(dir, "PWNED")); err == nil {
			t.Fatalf("branch name was executed as shell code (PWNED in %s)", dir)
		}
	}
}

func TestReadWorkspaceNamesAWorktreeAfterItsMainCheckout(t *testing.T) {
	f := newFixture(t)
	tree := filepath.Join(f.local, ".claude", "worktrees", "feat")
	f.git(f.local, "worktree", "add", "-q", "-b", "feat", tree)
	ws := f.workspace(tree)
	if ws.Name != "api" || ws.MainRoot != f.local {
		t.Errorf("Name = %q, MainRoot = %q; want api, %q", ws.Name, ws.MainRoot, f.local)
	}
}

func TestARepositoryWithoutCommitsIsHandedOffAndComesBackWithItsFirstCommit(t *testing.T) {
	f := newFixture(t)
	empty := filepath.Join(f.home, "laptop", "fresh", "fresh")
	f.git(f.home, "init", "-q", "-b", "main", empty)
	f.write(empty, "staged.txt", "staged")
	f.git(empty, "add", "staged.txt")
	f.write(empty, "loose.txt", "not staged")
	ws := f.workspace(empty)
	if ws.Git == nil || ws.Git.Head != "" || ws.Git.Branch != "main" {
		t.Fatalf("workspace = %+v", ws.Git)
	}
	r := f.remoteHost()
	where, err := place(r, ws, []string{"~/developer"}, "fresh", nil)
	if err != nil || where.NewFolder == "" {
		t.Fatalf("first handoff: %+v, %v", where, err)
	}
	must(t, f.push(r, ws, where))
	dir := where.Root
	if got, want := f.git(dir, "status", "--porcelain"), f.git(empty, "status", "--porcelain"); got != want {
		t.Errorf("status:\n%s\nwant:\n%s", got, want)
	}
	if got := f.git(dir, "symbolic-ref", "--short", "HEAD"); got != "main" {
		t.Errorf("branch = %q", got)
	}
	must(t, park(f.machine(), ws.Root, ws))

	home := f.machine()
	f.git(dir, "commit", "-q", "-m", "first commit, made on the server")
	back, err := readWorkspace(r, dir, nil, nil)
	must(t, err)
	if where, err = place(home, back, []string{"~/laptop"}, "fresh", nil); err != nil || where.Root != empty {
		t.Fatalf("pulling back placed at %+v, %v; want %s", where, err, empty)
	}
	must(t, checkoutAccepts(home, where.Root, back))
	if err := sendGit(r, home, back, empty, "apply"); err != nil {
		t.Fatalf("pulling back: %v", err)
	}
	if got := f.git(empty, "log", "--format=%s"); got != "first commit, made on the server" {
		t.Errorf("laptop log = %q", got)
	}
	if got := f.read(empty, "loose.txt"); got != "not staged" {
		t.Errorf("loose.txt = %q", got)
	}
}

func TestInspectingFromASubfolderFindsLFSFilesAndSecretsAcrossTheRepository(t *testing.T) {
	f := newFixture(t)
	f.write(f.local, ".gitattributes", "assets/** filter=lfs\n")
	f.write(f.local, "assets/model.bin", "weights")
	f.write(f.local, "assets/it's \"odd\"\\.bin", "weights")
	f.write(f.local, "sub/.env", "SECRET=2")
	f.write(f.local, "sub/code.go", "package sub")
	f.write(f.local, ".gitignore", ".env*\nnode_modules/\nconfig/\n")
	f.write(f.local, "config/.env", "IN_AN_IGNORED_FOLDER=1")
	f.write(f.local, "config/app.json", "not a secret")
	f.write(f.local, "node_modules/pkg/.env", "not ours")
	f.write(f.local, "deep/er/.env.local", "NESTED=1")
	ws := f.workspace(filepath.Join(f.local, "sub"))
	if got := strings.Join(ws.LFS, "|"); got != "assets/it's \"odd\"\\.bin|assets/model.bin" {
		t.Errorf("LFS = %q", got)
	}
	if got := strings.Join(ws.Secrets, "|"); got != "config/.env|deep/er/.env.local|sub/.env" {
		t.Errorf("secrets = %q", got)
	}
	if ws.Subdir != "sub" {
		t.Errorf("subdir = %q", ws.Subdir)
	}
}

func TestUncommittedLFSFilesArriveWithTheirContent(t *testing.T) {
	f := newFixture(t)
	needs(t, "git-lfs")
	for _, repo := range []string{f.local, f.remote} {
		f.git(repo, "config", "filter.lfs.clean", "git-lfs clean -- %f")
		f.git(repo, "config", "filter.lfs.smudge", "git-lfs smudge -- %f")
		f.git(repo, "config", "filter.lfs.process", "git-lfs filter-process")
		f.git(repo, "config", "filter.lfs.required", "true")
	}
	f.write(f.local, ".gitattributes", "*.bin filter=lfs diff=lfs merge=lfs -text\n")
	f.git(f.local, "add", ".gitattributes")
	f.git(f.local, "commit", "-q", "-m", "lfs")
	f.git(f.remote, "pull", "-q", f.local, "main")
	f.write(f.local, "weights.bin", "committed but never uploaded")
	f.git(f.local, "add", "weights.bin")
	f.git(f.local, "commit", "-q", "-m", "weights")
	f.write(f.local, "model.bin", "real model bytes")
	ws := f.workspace(f.local)
	if strings.Join(ws.LFS, ",") != "model.bin" {
		t.Fatalf("LFS = %v, want model.bin", ws.LFS)
	}
	must(t, sendGit(f.machine(), f.remoteHost(), ws, f.remote, "apply"))
	if blob := f.git(f.remote, "cat-file", "-p", ws.Git.Worktree+":model.bin"); !strings.HasPrefix(blob, "version https://git-lfs") {
		t.Fatalf("the snapshot didn't go through the LFS filter: %q", blob)
	}
	if got := f.read(f.remote, "model.bin") + "|" + f.read(f.remote, "weights.bin"); got != "real model bytes|committed but never uploaded" {
		t.Errorf("LFS files on the server = %q", got)
	}
	if status := f.git(f.remote, "status", "--porcelain"); status != f.git(f.local, "status", "--porcelain") {
		t.Errorf("server status:\n%s", status)
	}
}

func TestChangesInsideASubmoduleMove(t *testing.T) {
	f := newFixture(t)
	lib := filepath.Join(f.home, "upstream", "lib")
	f.git(f.home, "init", "-q", "-b", "main", lib)
	f.write(lib, "lib.txt", "v1")
	f.git(lib, "add", ".")
	f.git(lib, "commit", "-q", "-m", "lib")
	f.git(f.local, "-c", "protocol.file.allow=always", "submodule", "add", "-q", lib, "vendor/my lib")
	f.git(f.local, "commit", "-q", "-m", "add lib")
	f.git(f.remote, "pull", "-q", f.local, "main")

	f.write(filepath.Join(f.local, "vendor/my lib"), "lib.txt", "edited inside the submodule")
	f.write(filepath.Join(f.local, "vendor/my lib"), "new.txt", "new inside the submodule")
	ws := f.workspace(f.local)
	if len(ws.Submodules) != 1 || ws.Submodules[0].Subpath != "vendor/my lib" {
		t.Fatalf("submodules = %+v", ws.Submodules)
	}
	if inside := f.workspace(filepath.Join(f.local, "vendor/my lib")); inside.Root != f.local || inside.Name != "api" || inside.Subdir != "vendor/my lib" {
		t.Errorf("a session started inside the submodule reads as root %s, name %s, subdir %s", inside.Root, inside.Name, inside.Subdir)
	}
	r := f.remoteHost()
	must(t, f.push(r, ws, Placement{Root: f.remote}))
	sub := filepath.Join(f.remote, "vendor/my lib")
	if got := f.read(sub, "lib.txt") + "|" + f.read(sub, "new.txt"); got != "edited inside the submodule|new inside the submodule" {
		t.Errorf("submodule on the server = %q", got)
	}
	if got := f.git(sub, "remote", "get-url", "origin"); got != lib {
		t.Errorf("the submodule created on the server has origin %q, want %q", got, lib)
	}
	if got := f.git(f.remote, "config", "submodule.vendor/my lib.url"); got != lib {
		t.Errorf("the submodule wasn't initialized on the server: url %q", got)
	}
	back, err := readWorkspace(r, f.remote, nil, nil)
	must(t, err)
	if len(back.Submodules) != 1 {
		t.Errorf("the server doesn't see the submodule it was given: %+v", back.Submodules)
	}
}

func TestSecretsAreFoundPastUnreadableFoldersAndSymlinkedOnesArriveAsFiles(t *testing.T) {
	f := newFixture(t)
	f.write(f.home, "shared/.env", "SHARED=1")
	must(t, os.Chmod(filepath.Join(f.home, "shared/.env"), 0o600))
	must(t, os.Symlink(filepath.Join(f.home, "shared/.env"), filepath.Join(f.local, ".env")))
	if os.Geteuid() != 0 {
		locked := filepath.Join(f.local, "pgdata")
		must(t, os.Mkdir(locked, 0o000))
		t.Cleanup(func() { os.Chmod(locked, 0o755) })
	}
	f.write(f.local, ".gitignore", ".env*\nnode_modules/\npgdata/\n")
	ws := f.workspace(f.local)
	if got := strings.Join(ws.Secrets, ","); got != ".env" {
		t.Fatalf("secrets = %q", got)
	}
	must(t, f.push(f.remoteHost(), ws, Placement{Root: f.remote}))
	info, err := os.Lstat(filepath.Join(f.remote, ".env"))
	must(t, err)
	if !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 || f.read(f.remote, ".env") != "SHARED=1" {
		t.Errorf(".env on the server is %s with %q, want a regular -rw------- file with SHARED=1", info.Mode(), f.read(f.remote, ".env"))
	}
}

func TestTheExistingCloneIsFoundAndCountedOnce(t *testing.T) {
	for _, c := range []struct {
		name  string
		setup func(t *testing.T, f *fixture) (roots []string, want string)
	}{
		{"reached directly and through a symlinked folder", func(t *testing.T, f *fixture) ([]string, string) {
			must(t, os.Symlink(f.home, filepath.Join(f.home, "via")))
			return []string{"~/developer", "~/via/developer"}, f.remote
		}},
		{"with no remote, by its first commit", func(t *testing.T, f *fixture) ([]string, string) {
			f.git(f.local, "remote", "remove", "origin")
			f.git(f.remote, "remote", "remove", "origin")
			return []string{"~/developer"}, f.remote
		}},
		{"through an ssh alias in its origin", func(t *testing.T, f *fixture) ([]string, string) {
			f.write(f.home, ".fake-ssh-hosts", "github-work github.com\n")
			f.git(f.local, "remote", "set-url", "origin", "git@github-work:acme/api.git")
			return []string{"~/developer"}, f.remote
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			roots, want := c.setup(t, f)
			r := f.remoteHost()
			clones, err := listClones(r, roots)
			must(t, err)
			if got, err := matchClone(clones, f.workspace(f.local), r.Name()); err != nil || got != want {
				t.Errorf("matchClone = %q, %v; want %s", got, err, want)
			}
		})
	}
}

func TestAnOriginEachMachineResolvesDifferentlyMatchesByItsRawURL(t *testing.T) {
	ws := Workspace{Git: &GitState{Origin: "git@gitea:acme/api.git", OriginKey: "homelab.tailnet/acme/api"}}
	resolved := []Clone{{Dir: "/srv/api", Origin: "git@gitea:acme/api", OriginKey: "localhost/acme/api"}}
	if got, err := matchClone(resolved, ws, "server"); err != nil || got != "/srv/api" {
		t.Errorf("matchClone = %q, %v", got, err)
	}
}

func TestACopyCutOffMidwayLeavesTheDestinationUntouched(t *testing.T) {
	f := newFixture(t)
	f.tool("ssh", strings.Replace(fakeSSH, `exec "${MAGI_TEST_LOGIN_SHELL:-sh}" -c "$*"`, `sh -c "$*" | head -c 1500000`, 1))
	src := filepath.Join(f.home, "developer", "notes")
	dst := filepath.Join(f.home, "laptop", "notes")
	big := make([]byte, 3000000)
	if _, err := rand.Read(big); err != nil {
		t.Fatal(err)
	}
	f.write(src, "big", string(big))
	f.write(dst, "big", "old")
	if err := sh.Transfer(f.remoteHost(), src, sh.Archive{Paths: []string{"big"}}, f.machine(), dst); err == nil {
		t.Fatal("a copy cut off midway succeeded")
	}
	if got := f.read(dst, "big"); got != "old" {
		t.Errorf("big was replaced by %d bytes from a cut-off copy", len(got))
	}
	entries, err := os.ReadDir(dst)
	if err != nil || len(entries) != 1 {
		t.Errorf("the destination holds %v, %v; want only big", entries, err)
	}
}

func TestAShallowCloneHandsOffIntoANewFolderFilledFromOriginWhenItCanBeReachedAndKeepsAFullCloneFull(t *testing.T) {
	for _, reachable := range []bool{false, true} {
		t.Run(fmt.Sprint("origin reachable: ", reachable), func(t *testing.T) {
			f := newFixture(t)
			shallow, upstream := filepath.Join(f.home, "laptop", "shallow", "api"), filepath.Join(f.home, "upstream", "api.git")
			f.git(f.home, "clone", "-q", "--bare", f.local, upstream)
			f.commits("second", "third")
			f.git(f.local, "push", "-q", upstream, "main")
			f.git(f.home, "clone", "-q", "--depth", "1", "file://"+upstream, shallow)
			f.git(shallow, "remote", "set-url", "origin", "git@github.com:acme/unreachable.git")
			f.write(shallow, "wip.txt", "uncommitted")
			if reachable {
				f.git(shallow, "remote", "set-url", "origin", "file://"+upstream)
			}
			ws := f.workspace(shallow)
			r := f.remoteHost()
			where, err := place(r, ws, []string{"~/developer"}, "shallow", nil)
			if err != nil || where.NewFolder == "" {
				t.Fatalf("placed at %+v, %v", where, err)
			}
			if err := f.push(r, ws, where); err != nil {
				t.Fatalf("handing off a shallow clone into a new folder: %v", err)
			}
			if got := f.git(where.Root, "rev-parse", "HEAD"); got != ws.Git.Head {
				t.Errorf("HEAD on the server = %s, want %s", got, ws.Git.Head)
			}
			if got := f.read(where.Root, "wip.txt"); got != "uncommitted" {
				t.Errorf("wip.txt = %q", got)
			}
			if !reachable {
				if got := f.git(where.Root, "rev-list", "HEAD"); got != ws.Git.Head {
					t.Errorf("history on the server = %s, want only %s", got, ws.Git.Head)
				}
				return
			}
			if got := f.git(where.Root, "rev-parse", "origin/main"); got != ws.Git.Head {
				t.Errorf("origin/main on the server = %s, want %s", got, ws.Git.Head)
			}
		})
	}
	t.Run("into a full clone, which stays full", func(t *testing.T) {
		f := newFixture(t)
		f.commits("second")
		f.git(f.remote, "pull", "-q", "--ff-only", f.local, "main")
		f.commits("third")
		shallow := filepath.Join(f.home, "laptop", "shallow", "api")
		f.git(f.home, "clone", "-q", "--depth", "1", "file://"+f.local, shallow)
		ws := f.workspace(shallow)
		if err := sendGit(f.machine(), f.remoteHost(), ws, f.remote, "apply"); err != nil {
			t.Fatalf("sending a shallow clone into a full one: %v", err)
		}
		if got := f.git(f.remote, "rev-parse", "--is-shallow-repository"); got != "false" {
			t.Error("the full clone became shallow")
		}
		if got := f.git(f.remote, "rev-list", "--count", "HEAD"); got != "3" {
			t.Errorf("history there has %s commits, want 3", got)
		}
	})
}

func (f *fixture) commits(names ...string) {
	f.t.Helper()
	for _, n := range names {
		f.write(f.local, n+".txt", n)
		f.git(f.local, "add", ".")
		f.git(f.local, "commit", "-q", "-m", n)
	}
}
