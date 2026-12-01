/* Runs the mem test as a child and checks that memory Go releases is really
 * returned to QNX. The child prints "PHASE <name> ..." lines and waits for
 * one byte on stdin after each. At every phase the harness reads free system
 * memory (the size of /proc on QNX) and records how much the child holds
 * beyond the moment before fork.
 *
 * Exits 0 only if the child exits 0, every phase appears in order, and the
 * held memory rises by at least ALLOC_MIN MiB while 64 MiB is live and falls
 * back to within RELEASE_MAX MiB of the baseline phase after release, and the
 * startup footprint stays under STARTUP_MAX MiB. The system-wide reading
 * moves by about 1 MiB on an idle guest; the thresholds leave room for that
 * and for the runtime's own small allocations. */
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/stat.h>
#include <sys/wait.h>
#include <unistd.h>

#define MIB (1024LL * 1024LL)
#define ALLOC_MIN 56   /* of the 64 MiB the child keeps live */
#define RELEASE_MAX 12 /* above the baseline phase */
#define STARTUP_MAX 16 /* held at the baseline phase: runtime, binary, libc */

static const char *phases[] = { "baseline", "allocated", "freed", "reallocated", "limit" };
#define NPHASES (int)(sizeof phases / sizeof phases[0])

static long long freemem(void)
{
	struct stat st;
	if (stat("/proc", &st) != 0) {
		perror("stat /proc");
		exit(1);
	}
	return (long long)st.st_size;
}

static int failures;

static void expect(int ok, const char *what, long long got, const char *unit)
{
	printf("%s %s (%lld%s)\n", ok ? "PASS" : "FAIL", what, got, unit);
	failures += !ok;
}

int main(int argc, char **argv)
{
	if (argc < 2) {
		fprintf(stderr, "usage: memharness prog [args]\n");
		return 2;
	}
	int in[2], out[2];
	if (pipe(in) || pipe(out)) {
		perror("pipe");
		return 1;
	}
	long long before = freemem();
	pid_t pid = fork();
	if (pid < 0) {
		perror("fork");
		return 1;
	}
	if (pid == 0) {
		dup2(in[0], 0);
		dup2(out[1], 1);
		dup2(out[1], 2); /* Go println writes to stderr */
		close(in[1]);
		close(out[0]);
		execv(argv[1], argv + 1);
		perror("execv");
		_exit(127);
	}
	close(in[0]);
	close(out[1]);

	long long held[NPHASES];
	int seen = 0;
	FILE *f = fdopen(out[0], "r");
	char line[512];
	while (fgets(line, sizeof line, f)) {
		line[strcspn(line, "\n")] = 0;
		if (strncmp(line, "PHASE ", 6) != 0) {
			printf("%s\n", line);
			continue;
		}
		long long h = (before - freemem()) / MIB;
		printf("%-72s measured_held_mib %lld\n", line, h);
		fflush(stdout);
		size_t n = strlen(phases[seen < NPHASES ? seen : 0]);
		if (seen >= NPHASES || strncmp(line + 6, phases[seen], n) != 0 || line[6 + n] != ' ') {
			printf("FAIL unexpected phase line (expected %s)\n", seen < NPHASES ? phases[seen] : "end");
			failures++;
		} else {
			held[seen++] = h;
		}
		if (write(in[1], "", 1) != 1)
			break;
	}
	close(in[1]);

	int status;
	if (waitpid(pid, &status, 0) != pid) {
		perror("waitpid");
		return 1;
	}
	int code = WIFEXITED(status) ? WEXITSTATUS(status) : 128 + WTERMSIG(status);
	printf("child exit %d\n", code);
	expect(code == 0, "child exited 0", code, " = exit status");
	expect(seen == NPHASES, "all phases reported", seen, " phases");
	if (seen == NPHASES) {
		long long base = held[0];
		expect(base <= STARTUP_MAX, "startup footprint", base, " MiB held");
		expect(held[1] - base >= ALLOC_MIN, "64 MiB live is visible to the system", held[1] - base, " MiB above baseline");
		expect(held[2] - base <= RELEASE_MAX, "FreeOSMemory returns it", held[2] - base, " MiB above baseline");
		expect(held[3] - base >= ALLOC_MIN, "reallocated 64 MiB is visible again", held[3] - base, " MiB above baseline");
		expect(held[4] - base <= RELEASE_MAX, "background scavenger returns it under a memory limit", held[4] - base, " MiB above baseline");
	}
	printf("MEMHARNESS %s\n", failures ? "FAILED" : "PASSED");
	return failures ? 1 : 0;
}
