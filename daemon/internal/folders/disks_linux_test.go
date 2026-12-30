package folders

import "testing"

func TestMounts(t *testing.T) {
	d := parseMounts(`22 1 8:1 / / rw,relatime shared:1 - ext4 /dev/sda1 rw
23 22 0:21 / /proc rw - proc proc rw
40 22 0:44 / /home/me/far\040away rw master:3 - nfs4 server:/x rw
41 22 0:45 / /mnt/host rw - 9p C: rw
42 22 0:46 / /srv/keys rw - fuse.sshfs me@server: rw
43 22 8:2 / /data rw - xfs /dev/sdb rw
44 43 0:47 / /data rw - autofs systemd-1 rw
broken
`)
	for path, want := range map[string]bool{"/": true, "/home/me": true, "/home/me/far away": false, "/home/me/far away/x": false, "/proc/1": false, "/mnt/host/c": false,
		"/mnt": true, "/srv/keys": false, "/data/x": false} {
		if d.has(path) != want {
			t.Errorf("%s: %v", path, !want)
		}
	}
	if !d.away("/home/me/far away") || d.away("/home/me") || d.away("/") {
		t.Error("what is mounted from elsewhere is not told apart")
	}
	if !readDisks().has("/") && !readDisks().has(t.TempDir()) {
		t.Error("nothing is on this machine")
	}
}
