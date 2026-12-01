/* How many separate mappings can a QNX 8 process hold? Splits a PROT_NONE
 * reservation by remapping every other page read-write with MAP_FIXED (as the
 * Go runtime's release/recommit does) until mmap fails or the cap is reached,
 * then remaps the whole range PROT_NONE and checks that splitting can start
 * again (the pieces merge or are freed). */
#include <errno.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/mman.h>

#define PAGE 4096L

static long split(char *base, long pages)
{
	long made = 0;
	for (long i = 0; i < pages; i += 2) {
		if (mmap(base + i * PAGE, PAGE, PROT_READ | PROT_WRITE, MAP_ANON | MAP_PRIVATE | MAP_FIXED, -1, 0) == MAP_FAILED) {
			printf("  mmap failed after %ld split pages (~%ld mappings): errno %d (%s)\n", made, 2 * made, errno, strerror(errno));
			return made;
		}
		base[i * PAGE] = 1;
		made++;
	}
	printf("  split %ld pages (~%ld mappings) without failure\n", made, 2 * made);
	return made;
}

int main(int argc, char **argv)
{
	long pages = (argc > 1 ? atol(argv[1]) : 131072); /* 512 MiB of address space */
	char *base = mmap(NULL, pages * PAGE, PROT_NONE, MAP_ANON | MAP_PRIVATE, -1, 0);
	if (base == MAP_FAILED) {
		perror("reserve");
		return 1;
	}
	printf("round 1:\n");
	split(base, pages);
	if (mmap(base, pages * PAGE, PROT_NONE, MAP_ANON | MAP_PRIVATE | MAP_FIXED, -1, 0) == MAP_FAILED) {
		printf("whole-range PROT_NONE remap failed: errno %d (%s)\n", errno, strerror(errno));
		return 1;
	}
	printf("round 2 (after remapping the whole range PROT_NONE):\n");
	split(base, pages);
	return 0;
}
