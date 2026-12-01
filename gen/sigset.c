#include <signal.h>
#include <stdint.h>
#include <stdio.h>
#include <string.h>
#include <sys/time.h>
int main(void)
{
    int sigs[] = { SIGHUP, SIGUSR1, SIGPROF, SIGRTMIN, SIGRTMAX };
    for (unsigned i = 0; i < sizeof sigs / sizeof sigs[0]; i++) {
        sigset_t s; uint64_t raw;
        sigemptyset(&s); sigaddset(&s, sigs[i]);
        memcpy(&raw, &s, sizeof raw);
        printf("sig %2d -> raw %#018llx (bit %d)\n", sigs[i], (unsigned long long)raw, __builtin_ctzll(raw));
    }
    printf("timeval tv_sec size %zu\n", sizeof(((struct timeval *)0)->tv_sec));
    return 0;
}
