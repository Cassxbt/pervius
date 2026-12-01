/* Footprint probe for Go's arena index: does QNX 8 commit memory for read-only
 * or PROT_NONE anonymous mappings, and which hint addresses does it honour? */
#include <stdint.h>
#include <stdio.h>
#include <sys/mman.h>
#include <sys/stat.h>

#define MIB (1024L * 1024L)

static long long freemem(void)
{
	struct stat st;
	stat("/proc", &st);
	return (long long)st.st_size;
}

static void cost(const char *what, int prot, int flags)
{
	long long a = freemem();
	void *p = mmap(NULL, 32 * MIB, prot, MAP_ANON | MAP_PRIVATE | flags, -1, 0);
	long long b = freemem();
	printf("32 MiB %-28s committed %lld MiB\n", what, (a - b) / MIB);
	if (p != MAP_FAILED && prot & PROT_READ)
		printf("   first byte reads %d\n", *(volatile unsigned char *)p);
	munmap(p, 32 * MIB);
}

int main(void)
{
	cost("PROT_READ|PROT_WRITE", PROT_READ | PROT_WRITE, 0);
	cost("PROT_READ", PROT_READ, 0);
	cost("PROT_NONE", PROT_NONE, 0);
	cost("PROT_READ|WRITE MAP_LAZY", PROT_READ | PROT_WRITE, MAP_LAZY);

	for (int bits = 36; bits <= 48; bits++) {
		uintptr_t hint = (uintptr_t)1 << bits;
		void *p = mmap((void *)hint, 1 << 20, PROT_NONE, MAP_ANON | MAP_PRIVATE, -1, 0);
		printf("hint 2^%d -> %p%s\n", bits, p, p == (void *)hint ? " (honoured)" : "");
		if (p != MAP_FAILED)
			munmap(p, 1 << 20);
	}
	return 0;
}
