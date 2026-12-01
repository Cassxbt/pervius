/* Does QNX 8 poll() clear revents for entries with fd < 0? The Go netpoller
 * parks unwatched descriptors at fd -1 and counts ready entries from revents. */
#include <poll.h>
#include <stdio.h>
#include <unistd.h>

int main(void)
{
	int p[2];
	pipe(p);
	write(p[1], "x", 1);
	struct pollfd f[2] = {
		{ .fd = -1, .events = POLLIN, .revents = POLLIN | POLLHUP | POLLNVAL },
		{ .fd = p[0], .events = POLLIN, .revents = 0 },
	};
	int n = poll(f, 2, 100);
	printf("n=%d revents[fd -1]=%#x revents[pipe]=%#x -> %s\n", n, f[0].revents, f[1].revents,
	       n == 1 && f[0].revents == 0 ? "PASS: stale revents cleared" : "FAIL");
	return !(n == 1 && f[0].revents == 0);
}
