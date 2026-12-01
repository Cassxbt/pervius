#include <dirent.h>
#include <errno.h>
#include <fcntl.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/stat.h>
#include <unistd.h>

static void list(const char *what, DIR *d) {
	struct dirent *e;
	printf("%s:", what);
	if (!d) { printf(" fdopendir failed: %s\n", strerror(errno)); return; }
	while ((e = readdir(d)) != NULL)
		if (strcmp(e->d_name, ".") && strcmp(e->d_name, "..")) printf(" %s", e->d_name);
	printf("\n");
}

static void run(const char *base, int extra, const char *label) {
	char a[256], b[256], p[300];
	snprintf(a, sizeof a, "%s/A", base);
	snprintf(b, sizeof b, "%s/B", base);
	mkdir(a, 0700);
	snprintf(p, sizeof p, "%s/orig", a); close(open(p, O_CREAT|O_WRONLY, 0600));
	int fd = open(a, O_RDONLY|extra);
	struct stat s0, s1;
	fstat(fd, &s0);
	DIR *early = fdopendir(dup(fd));
	rename(a, b);
	mkdir(a, 0700);
	snprintf(p, sizeof p, "%s/decoy", a); close(open(p, O_CREAT|O_WRONLY, 0600));
	printf("== %s (fd=%d)\n", label, fd);
	int r = fstat(fd, &s1);
	printf("fstat after rename: r=%d ino before=%llu after=%llu (%s)\n", r, (unsigned long long)s0.st_ino, (unsigned long long)s1.st_ino, s0.st_ino == s1.st_ino ? "same dir" : "NEW dir");
	list("DIR opened before rename", early);
	list("DIR opened after rename", fdopendir(dup(fd)));
	int o = openat(fd, "orig", O_RDONLY), dcy = openat(fd, "decoy", O_RDONLY);
	printf("openat orig=%s decoy=%s\n", o >= 0 ? "found" : strerror(errno), dcy >= 0 ? "found" : "missing");
	char cwd[512]; char *old = getcwd(cwd, sizeof cwd);
	if (fchdir(fd) == 0) { char w[512]; getcwd(w, sizeof w); printf("fchdir -> %s, orig %s, decoy %s\n", w, access("orig", F_OK) == 0 ? "here" : "absent", access("decoy", F_OK) == 0 ? "here" : "absent"); chdir(old); }
	else printf("fchdir: %s\n", strerror(errno));
	snprintf(p, sizeof p, "rm -rf %s %s", a, b); system(p);
}

int main(int argc, char **argv) {
	run(argv[1], O_DIRECTORY, "O_DIRECTORY");
	run(argv[1], 0, "plain O_RDONLY");
	return 0;
}
