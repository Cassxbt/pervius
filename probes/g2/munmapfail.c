/* Which munmap arguments does QNX 8 reject? Used to pick a failing call for the ABI test. */
#include <errno.h>
#include <stdio.h>
#include <sys/mman.h>
int main(void)
{
	char *p = mmap(NULL, 8192, PROT_READ | PROT_WRITE, MAP_ANON | MAP_PRIVATE, -1, 0);
	struct { const char *what; void *a; size_t n; } c[] = {
		{ "unaligned addr", p + 1, 4096 },
		{ "len 0", p, 0 },
		{ "kernel-half addr", (void *)0xffff000000000000ul, 4096 },
		{ "huge len", p, ~(size_t)0 },
	};
	for (unsigned i = 0; i < sizeof c / sizeof c[0]; i++) {
		errno = 0;
		int r = munmap(c[i].a, c[i].n);
		printf("munmap(%s) = %d errno=%d\n", c[i].what, r, r ? errno : 0);
	}
	return 0;
}
