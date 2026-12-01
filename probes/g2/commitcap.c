/* With memory nearly exhausted by memhog, how much more can a fresh process
 * map read-write and touch, and what does free memory (size of /proc) say? */
#include <errno.h>
#include <stdio.h>
#include <string.h>
#include <sys/mman.h>
#include <sys/stat.h>

#define MIB (1024LL * 1024LL)

static long long freemem(void)
{
	struct stat st;
	return stat("/proc", &st) == 0 ? (long long)st.st_size : 0;
}

int main(void)
{
	long long total = 0;
	printf("free before: %lld MiB\n", freemem() / MIB);
	for (;;) {
		void *p = mmap(NULL, 4 * MIB, PROT_READ | PROT_WRITE, MAP_ANON | MAP_PRIVATE, -1, 0);
		if (p == MAP_FAILED) {
			printf("mmap failed after %lld MiB: errno %d (%s), free now %lld MiB\n", total / MIB, errno, strerror(errno), freemem() / MIB);
			break;
		}
		memset(p, 1, 4 * MIB);
		total += 4 * MIB;
		if (total % (64 * MIB) == 0)
			printf("  mapped+touched %lld MiB, free now %lld MiB\n", total / MIB, freemem() / MIB);
		if (total >= 512 * MIB)
			break;
	}
	return 0;
}
