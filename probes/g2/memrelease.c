/* G2 memory-release probe: does a MAP_FIXED remap give physical memory back to QNX?
 * Free system memory is read as the size of /proc (QNX convention used by pidin).
 * Each step reports the change in free memory against a 64 MiB region. */
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/mman.h>
#include <sys/stat.h>

#define MIB (1024L * 1024L)
#define LEN (64 * MIB)

static long long freemem(void)
{
	struct stat st;
	if (stat("/proc", &st) != 0) {
		perror("stat /proc");
		exit(1);
	}
	return (long long)st.st_size;
}

static long long base;

static void step(const char *what)
{
	long long now = freemem();
	printf("%-44s free=%lld MiB  used-vs-start=%+lld MiB\n", what, now / MIB, (base - now) / MIB);
}

static int allzero(const unsigned char *p, size_t n)
{
	for (size_t i = 0; i < n; i += 4096)
		if (p[i] != 0)
			return 0;
	return 1;
}

int main(void)
{
	base = freemem();
	step("start");

	unsigned char *r = mmap(NULL, LEN, PROT_NONE, MAP_ANON | MAP_PRIVATE, -1, 0);
	if (r == MAP_FAILED) { perror("reserve"); return 1; }
	step("reserve PROT_NONE (sysReserve)");

	if (mmap(r, LEN, PROT_READ | PROT_WRITE, MAP_ANON | MAP_PRIVATE | MAP_FIXED, -1, 0) != r) { perror("map"); return 1; }
	step("map RW MAP_FIXED, untouched (sysMap)");

	memset(r, 0xa5, LEN);
	step("touch every page");

	if (posix_madvise(r, LEN, POSIX_MADV_DISCARD_NP) != 0) perror("posix_madvise");
	step("posix_madvise DISCARD_NP");

	if (mmap(r, LEN, PROT_NONE, MAP_ANON | MAP_PRIVATE | MAP_FIXED, -1, 0) != r) { perror("unused"); return 1; }
	step("remap PROT_NONE MAP_FIXED (sysUnused)");

	if (mmap(r, LEN, PROT_READ | PROT_WRITE, MAP_ANON | MAP_PRIVATE | MAP_FIXED, -1, 0) != r) { perror("used"); return 1; }
	step("remap RW MAP_FIXED (sysUsed)");
	printf("contents after recommit all zero: %s\n", allzero(r, LEN) ? "yes" : "NO");

	memset(r, 0x5a, LEN);
	step("touch again");

	if (mmap(r, LEN, PROT_READ | PROT_WRITE, MAP_ANON | MAP_PRIVATE | MAP_FIXED, -1, 0) != r) { perror("rw-remap"); return 1; }
	step("remap RW over RW (release, stay accessible)");
	printf("contents after RW remap all zero: %s\n", allzero(r, LEN) ? "yes" : "NO");

	if (munmap(r, LEN) != 0) { perror("munmap"); return 1; }
	step("munmap");
	return 0;
}
