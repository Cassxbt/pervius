/* Layouts the Go net package needs to walk getifaddrs() results on QNX. */
#include <ifaddrs.h>
#include <net/if.h>
#include <net/if_dl.h>
#include <stddef.h>
#include <stdio.h>

#define OFF(t, f) printf("offsetof(%s, %s) = %zu (size %zu)\n", #t, #f, offsetof(t, f), sizeof(((t *)0)->f))

int main(void)
{
	printf("sizeof(struct ifaddrs) = %zu\n", sizeof(struct ifaddrs));
	OFF(struct ifaddrs, ifa_next);
	OFF(struct ifaddrs, ifa_name);
	OFF(struct ifaddrs, ifa_flags);
	OFF(struct ifaddrs, ifa_addr);
	OFF(struct ifaddrs, ifa_netmask);
	OFF(struct ifaddrs, ifa_dstaddr);
	OFF(struct ifaddrs, ifa_data);
	OFF(struct if_data, ifi_mtu);
	OFF(struct sockaddr_dl, sdl_index);
	OFF(struct sockaddr_dl, sdl_nlen);
	OFF(struct sockaddr_dl, sdl_alen);
	OFF(struct sockaddr_dl, sdl_data);
	printf("IFF_UP=%#x IFF_BROADCAST=%#x IFF_LOOPBACK=%#x IFF_POINTOPOINT=%#x IFF_RUNNING=%#x IFF_MULTICAST=%#x\n",
	       IFF_UP, IFF_BROADCAST, IFF_LOOPBACK, IFF_POINTOPOINT, IFF_RUNNING, IFF_MULTICAST);
	return 0;
}
