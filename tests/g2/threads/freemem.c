/* Prints free system memory in KiB (the size of /proc on QNX). */
#include <stdio.h>
#include <sys/stat.h>
int main(void)
{
	struct stat st;
	if (stat("/proc", &st) != 0)
		return 1;
	printf("%lld\n", (long long)st.st_size / 1024);
	return 0;
}
