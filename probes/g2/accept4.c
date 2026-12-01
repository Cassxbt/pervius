/* Does QNX 8.0's libc provide a working accept4()? sys/socket.h declares it
 * for user space (under __BSD_VISIBLE); check that it links and applies
 * SOCK_CLOEXEC and SOCK_NONBLOCK to the accepted socket. */
#include <fcntl.h>
#include <netinet/in.h>
#include <stdio.h>
#include <string.h>
#include <sys/socket.h>
#include <unistd.h>

int main(void)
{
	int l = socket(AF_INET, SOCK_STREAM, 0);
	struct sockaddr_in a;
	memset(&a, 0, sizeof a);
	a.sin_len = sizeof a;
	a.sin_family = AF_INET;
	a.sin_addr.s_addr = htonl(INADDR_LOOPBACK);
	socklen_t al = sizeof a;
	if (bind(l, (struct sockaddr *)&a, sizeof a) || listen(l, 1) || getsockname(l, (struct sockaddr *)&a, &al)) {
		perror("setup");
		return 1;
	}
	int c = socket(AF_INET, SOCK_STREAM, 0);
	if (connect(c, (struct sockaddr *)&a, sizeof a)) {
		perror("connect");
		return 1;
	}
	int s = accept4(l, NULL, NULL, SOCK_CLOEXEC | SOCK_NONBLOCK);
	if (s < 0) {
		perror("accept4");
		return 1;
	}
	int cloexec = fcntl(s, F_GETFD) & FD_CLOEXEC;
	int nonblock = fcntl(s, F_GETFL) & O_NONBLOCK;
	printf("accept4 ok: FD_CLOEXEC %s, O_NONBLOCK %s\n", cloexec ? "set" : "MISSING", nonblock ? "set" : "MISSING");
	return !(cloexec && nonblock);
}
