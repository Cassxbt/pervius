/* Which library provides getifaddrs() on QNX 8.0, and what do the entries
 * look like? Go's net.Interfaces is built on it. */
#include <ifaddrs.h>
#include <net/if.h>
#include <net/if_dl.h>
#include <netinet/in.h>
#include <stdio.h>
#include <sys/socket.h>

int main(void)
{
	struct ifaddrs *ifa, *p;
	if (getifaddrs(&ifa) != 0) {
		perror("getifaddrs");
		return 1;
	}
	for (p = ifa; p; p = p->ifa_next) {
		int fam = p->ifa_addr ? p->ifa_addr->sa_family : -1;
		printf("%-8s flags=%#x family=%d len=%d", p->ifa_name, p->ifa_flags, fam, p->ifa_addr ? p->ifa_addr->sa_len : 0);
		if (fam == AF_LINK) {
			struct sockaddr_dl *dl = (struct sockaddr_dl *)p->ifa_addr;
			struct if_data *d = p->ifa_data;
			printf(" index=%d alen=%d type=%d mtu=%lu", dl->sdl_index, dl->sdl_alen, dl->sdl_type, d ? (unsigned long)d->ifi_mtu : 0UL);
		}
		printf(" if_nametoindex=%u\n", if_nametoindex(p->ifa_name));
	}
	freeifaddrs(ifa);
	return 0;
}
