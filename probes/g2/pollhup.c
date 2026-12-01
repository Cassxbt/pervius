/* What does QNX 8 poll() report for a hung-up descriptor when no events are
 * requested? POSIX says POLLHUP/POLLERR/POLLNVAL are always reported. If they
 * are, a poller that keeps an unwatched hung-up descriptor in its set spins. */
#include <errno.h>
#include <poll.h>
#include <stdio.h>
#include <string.h>
#include <sys/socket.h>
#include <unistd.h>

static void show(const char *what, int fd, short events)
{
	struct pollfd p = { .fd = fd, .events = events };
	int n = poll(&p, 1, 100);
	printf("%-44s events=%#06x -> n=%d revents=%#06x%s%s%s%s\n", what, events, n, p.revents,
	       p.revents & POLLIN ? " IN" : "", p.revents & POLLHUP ? " HUP" : "",
	       p.revents & POLLERR ? " ERR" : "", p.revents & POLLNVAL ? " NVAL" : "");
}

int main(void)
{
	int p[2];
	pipe(p);
	close(p[1]);
	show("pipe reader, writer closed", p[0], 0);
	show("pipe reader, writer closed", p[0], POLLIN);

	int q[2];
	pipe(q);
	close(q[0]);
	show("pipe writer, reader closed", q[1], 0);
	show("pipe writer, reader closed", q[1], POLLOUT);

	int s[2];
	if (socketpair(AF_UNIX, SOCK_STREAM, 0, s) != 0) {
		printf("socketpair: %s\n", strerror(errno));
	} else {
		close(s[1]);
		show("unix stream socket, peer closed", s[0], 0);
		show("unix stream socket, peer closed", s[0], POLLIN);
	}

	int fd = dup(0);
	close(fd);
	show("closed descriptor", fd, 0);

	struct pollfd neg = { .fd = -1, .events = POLLIN };
	printf("%-44s -> n=%d revents=%#06x\n", "fd -1 (must be ignored)", poll(&neg, 1, 50), neg.revents);
	return 0;
}
