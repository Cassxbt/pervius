/* Secure randomness on QNX 8.0 for Go's crypto/rand: QNX declares no
 * getrandom or getentropy, so the source is /dev/urandom. Checks that it
 * opens, never short-reads 32-byte requests, and returns distinct data. */
#include <fcntl.h>
#include <stdio.h>
#include <string.h>
#include <unistd.h>

int main(void)
{
	unsigned char a[32], b[32];
	int fd = open("/dev/urandom", O_RDONLY | O_CLOEXEC);
	if (fd < 0) {
		perror("open /dev/urandom");
		return 1;
	}
	int short_reads = 0;
	for (int i = 0; i < 10000; i++)
		if (read(fd, a, sizeof a) != (ssize_t)sizeof a)
			short_reads++;
	ssize_t na = read(fd, a, sizeof a), nb = read(fd, b, sizeof b);
	close(fd);
	int full = na == (ssize_t)sizeof a && nb == (ssize_t)sizeof b;
	int differ = full && memcmp(a, b, sizeof a) != 0;
	printf("open ok; short reads in 10000: %d; final reads %zd and %zd bytes; final two samples differ: %s\n",
	       short_reads, na, nb, differ ? "yes" : "NO");
	/* This shows the device is available and fills buffers; it is not a
	 * test of cryptographic quality. */
	return short_reads || !differ;
}
