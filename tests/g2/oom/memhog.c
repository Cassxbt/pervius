/* memhog LEAVE_MIB: commits free system memory in 4 MiB chunks until only
 * LEAVE_MIB remains, creates memhog.ready, then holds it until killed. */
#include <fcntl.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/mman.h>
#include <sys/stat.h>
#include <unistd.h>

#define MIB (1024LL * 1024LL)

static long long freemem(void)
{
	struct stat st;
	return stat("/proc", &st) == 0 ? (long long)st.st_size : 0;
}

int main(int argc, char **argv)
{
	long long leave = (argc > 1 ? atoll(argv[1]) : 24) * MIB;
	long long held = 0;
	unlink("memhog.ready");
	while (freemem() - 4 * MIB > leave) {
		void *p = mmap(NULL, 4 * MIB, PROT_READ | PROT_WRITE, MAP_ANON | MAP_PRIVATE, -1, 0);
		if (p == MAP_FAILED)
			break;
		memset(p, 1, 4 * MIB);
		held += 4 * MIB;
	}
	printf("memhog holds %lld MiB, %lld MiB free\n", held / MIB, freemem() / MIB);
	fflush(stdout);
	close(open("memhog.ready", O_CREAT | O_WRONLY, 0644));
	for (;;)
		pause();
}
