/*
 * G0: C OS-facility smoke coverage on the QNX 8 target, for the facilities a Go runtime port uses.
 * This is not Go runtime validation. Every check asserts a postcondition, every wait is bounded,
 * and a watchdog kills the process if anything hangs. Exit status is the failure count.
 *
 * Negative control: build with -DG0_BREAK_TLS to make tls_slot an ordinary shared variable;
 * the TLS checks must then fail.
 */
#include <arpa/inet.h>
#include <errno.h>
#include <netinet/in.h>
#include <poll.h>
#include <pthread.h>
#include <semaphore.h>
#include <signal.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/mman.h>
#include <sys/neutrino.h>
#include <sys/socket.h>
#include <time.h>
#include <unistd.h>

#ifdef G0_BREAK_TLS
#define TLS_QUALIFIER
#else
#define TLS_QUALIFIER __thread
#endif

enum { WORKERS = 16, ALT_SIZE = 64 * 1024 };

static int failures;

static void report(const char *name, int ok, const char *detail)
{
    printf("%s %-32s %s\n", ok ? "PASS" : "FAIL", name, detail ? detail : "");
    if (!ok)
        failures++;
}

static TLS_QUALIFIER volatile uintptr_t tls_slot;

struct worker {
    pthread_t thread;
    uintptr_t id;
    uintptr_t slot_addr;
    uintptr_t alt_lo, alt_hi;
    uintptr_t seen_in_handler;
    uintptr_t handler_frame;
    sem_t signalled;
};

static pthread_barrier_t all_live, all_checked;
static struct worker workers[WORKERS];
static pthread_key_t self_key;

static void on_usr1(int sig, siginfo_t *si, void *uc)
{
    (void)sig; (void)si; (void)uc;
    struct worker *w = pthread_getspecific(self_key);
    char frame;
    w->seen_in_handler = tls_slot;
    w->handler_frame = (uintptr_t)&frame;
    sem_post(&w->signalled);
}

static void *worker_main(void *arg)
{
    struct worker *w = arg;
    pthread_setspecific(self_key, w);

    void *alt = malloc(ALT_SIZE);
    stack_t ss = { .ss_sp = alt, .ss_size = ALT_SIZE, .ss_flags = 0 };
    if (alt && sigaltstack(&ss, NULL) == 0) {
        w->alt_lo = (uintptr_t)alt;
        w->alt_hi = w->alt_lo + ALT_SIZE;
    }
    tls_slot = w->id;
    w->slot_addr = (uintptr_t)&tls_slot;
    pthread_barrier_wait(&all_live);     /* every worker has written before anyone checks */
    pthread_barrier_wait(&all_checked);  /* stay alive until signals have been delivered */
    ss.ss_flags = SS_DISABLE;
    sigaltstack(&ss, NULL);
    free(alt);
    return NULL;
}

static int timed_wait(sem_t *s, int ms)
{
    struct timespec t;
    clock_gettime(CLOCK_REALTIME, &t);
    t.tv_sec += ms / 1000;
    t.tv_nsec += (ms % 1000) * 1000000L;
    if (t.tv_nsec >= 1000000000L) {
        t.tv_sec++;
        t.tv_nsec -= 1000000000L;
    }
    return sem_timedwait(s, &t);
}

static void check_threads_tls_signals(void)
{
    struct sigaction sa;
    memset(&sa, 0, sizeof sa);
    sa.sa_sigaction = on_usr1;
    sa.sa_flags = SA_SIGINFO | SA_ONSTACK;
    sigemptyset(&sa.sa_mask);
    int ok = sigaction(SIGUSR1, &sa, NULL) == 0 && pthread_key_create(&self_key, NULL) == 0 &&
             pthread_barrier_init(&all_live, NULL, WORKERS + 1) == 0 &&
             pthread_barrier_init(&all_checked, NULL, WORKERS + 1) == 0;
    report("signal + barrier setup", ok, NULL);
    if (!ok)
        return;

    int created = 0;
    for (int i = 0; i < WORKERS; i++) {
        workers[i].id = (uintptr_t)i + 1;
        sem_init(&workers[i].signalled, 0, 0);
        pthread_attr_t a;
        pthread_attr_init(&a);
        pthread_attr_setstacksize(&a, 128 * 1024);
        created += pthread_create(&workers[i].thread, &a, worker_main, &workers[i]) == 0;
        pthread_attr_destroy(&a);
    }
    report("create 16 pthreads", created == WORKERS, NULL);
    if (created != WORKERS)
        exit(failures);
    pthread_barrier_wait(&all_live);

    int distinct = 1;
    for (int i = 0; i < WORKERS; i++)
        for (int j = i + 1; j < WORKERS; j++)
            distinct &= workers[i].slot_addr != workers[j].slot_addr;

    int targeted = 1, own_value = 1, on_alt = 1;
    for (int i = 0; i < WORKERS; i++) {
        struct worker *w = &workers[i];
        targeted &= pthread_kill(w->thread, SIGUSR1) == 0 && timed_wait(&w->signalled, 2000) == 0;
        own_value &= w->seen_in_handler == w->id;
        on_alt &= w->alt_lo && w->handler_frame >= w->alt_lo && w->handler_frame < w->alt_hi;
    }
    pthread_barrier_wait(&all_checked);
    for (int i = 0; i < WORKERS; i++)
        pthread_join(workers[i].thread, NULL);

    report("__thread: 16 live, distinct", distinct, "addresses differ while all threads are alive");
    report("pthread_kill reaches each", targeted, "16 targeted SIGUSR1, each acknowledged");
    report("handler sees its own TLS", own_value, "value read inside each handler");
    report("handler on its own altstack", on_alt, "frame inside that thread's sigaltstack");
}

/*
 * Go's sysUnused wants pages whose contents can be dropped and that read as zero when reused.
 * Observe what each candidate primitive actually does instead of trusting a return code.
 */
static void check_memory(void)
{
    const size_t reserve = (size_t)1 << 30, chunk = (size_t)4 << 20;
    char *base = mmap(NULL, reserve, PROT_NONE, MAP_PRIVATE | MAP_ANON, -1, 0);
    report("reserve 1 GiB PROT_NONE", base != MAP_FAILED, base == MAP_FAILED ? strerror(errno) : NULL);
    if (base == MAP_FAILED)
        return;

    char *p = mmap(base, chunk, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANON | MAP_FIXED, -1, 0);
    int ok = p == base;
    if (ok) {
        memset(p, 0xa5, chunk);
        ok = p[0] == (char)0xa5 && p[chunk - 1] == (char)0xa5;
    }
    report("commit 4 MiB MAP_FIXED", ok, "inside the reservation, written and read back");
    if (!ok)
        return;

    size_t kept = 0;
    int rc = posix_madvise(p, chunk, POSIX_MADV_DISCARD_NP);
    for (size_t i = 0; i < chunk; i++)
        kept += p[i] == (char)0xa5;
    char detail[96];
    snprintf(detail, sizeof detail, "rc=%d, %zu of %zu bytes kept old contents", rc, kept, chunk);
    printf("OBS  %-32s %s\n", "posix_madvise(DISCARD_NP)", detail);

    char *q = mmap(base, chunk, PROT_NONE, MAP_PRIVATE | MAP_ANON | MAP_FIXED, -1, 0);
    char *r = q == base ? mmap(base, chunk, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANON | MAP_FIXED, -1, 0)
                        : MAP_FAILED;
    size_t zero = 0;
    if (r == base)
        for (size_t i = 0; i < chunk; i++)
            zero += r[i] == 0;
    snprintf(detail, sizeof detail, "%zu of %zu bytes zero after PROT_NONE remap + recommit", zero, chunk);
    report("MAP_FIXED remap drops contents", r == base && zero == chunk, detail);

    report("munmap reservation", munmap(base, reserve) == 0, NULL);
}

static void *serve_fragmented(void *arg)
{
    int c = accept(*(int *)arg, NULL, NULL);
    if (c >= 0) {
        write(c, "po", 2);
        usleep(20000);
        write(c, "ng", 2);
        close(c);
    }
    return NULL;
}

static void check_sockets(void)
{
    struct sockaddr_in a = { .sin_family = AF_INET, .sin_addr.s_addr = htonl(INADDR_LOOPBACK) };
    socklen_t len = sizeof a;
    int l = socket(AF_INET, SOCK_STREAM, 0);
    int ok = l >= 0 && bind(l, (void *)&a, sizeof a) == 0 && listen(l, 1) == 0 &&
             getsockname(l, (void *)&a, &len) == 0;
    pthread_t t;
    int started = ok && pthread_create(&t, NULL, serve_fragmented, &l) == 0;

    const char *step = "setup";
    int c = ok ? socket(AF_INET, SOCK_STREAM | SOCK_NONBLOCK, 0) : -1;
    ok &= c >= 0;
    if (ok && connect(c, (void *)&a, sizeof a) != 0) {
        step = "connect completion";
        struct pollfd pf = { .fd = c, .events = POLLOUT };
        int err = -1;
        socklen_t el = sizeof err;
        ok = errno == EINPROGRESS && poll(&pf, 1, 2000) == 1 &&
             getsockopt(c, SOL_SOCKET, SO_ERROR, &err, &el) == 0 && err == 0;
    }

    char buf[8] = {0};
    size_t got = 0;
    int eagain = 0, eof = 0;
    while (ok && !eof && got < sizeof buf - 1) {
        step = "poll/read";
        struct pollfd pf = { .fd = c, .events = POLLIN };
        if (poll(&pf, 1, 2000) != 1) {
            ok = 0;
            break;
        }
        ssize_t r = read(c, buf + got, sizeof buf - 1 - got);
        if (r > 0)
            got += (size_t)r;
        else if (r == 0)
            eof = 1;
        else if (errno == EAGAIN)
            eagain++;
        else
            ok = 0;
    }
    ok &= eof && got == 4 && memcmp(buf, "pong", 4) == 0;

    char detail[112];
    if (ok)
        snprintf(detail, sizeof detail, "fragmented reply reassembled, EOF seen, %d EAGAIN after POLLIN", eagain);
    else
        snprintf(detail, sizeof detail, "failed at %s: %s", step, strerror(errno));
    if (c >= 0)
        close(c);
    if (started)
        pthread_join(t, NULL);
    if (l >= 0)
        close(l);
    report("TCP: async connect + poll", ok, detail);
}

static void check_clocks(void)
{
    struct timespec a, b, d = { 0, 2 * 1000 * 1000 };
    int ok = clock_gettime(CLOCK_MONOTONIC, &a) == 0 && nanosleep(&d, NULL) == 0 &&
             clock_gettime(CLOCK_MONOTONIC, &b) == 0;
    long ns = (b.tv_sec - a.tv_sec) * 1000000000L + (b.tv_nsec - a.tv_nsec);
    char detail[80];
    snprintf(detail, sizeof detail, "asked 2 ms, measured %ld us (emulated; not a timing claim)", ns / 1000);
    report("CLOCK_MONOTONIC + nanosleep", ok && ns >= 2000000, detail);
}

static void *echo_server(void *arg)
{
    int chid = *(int *)arg;
    char msg[16];
    int rcvid = MsgReceive(chid, msg, sizeof msg, NULL);
    if (rcvid > 0) {
        msg[0] ^= 0x20;
        MsgReply(rcvid, 0, msg, sizeof msg);
    }
    return NULL;
}

static void check_message_passing(void)
{
    int chid = ChannelCreate(0);
    pthread_t t;
    int ok = chid >= 0 && pthread_create(&t, NULL, echo_server, &chid) == 0;
    int coid = ok ? ConnectAttach(0, 0, chid, _NTO_SIDE_CHANNEL, 0) : -1;
    char out[16] = "qnx", in[16] = {0};
    long rc = coid >= 0 ? MsgSend(coid, out, sizeof out, in, sizeof in) : -1;
    if (ok)
        pthread_join(t, NULL);
    report("MsgSend/Receive/Reply", rc == 0 && strcmp(in, "Qnx") == 0, "same-process echo only");

    /* TimerTimeout arms the next kernel call on this thread, so it must sit right before MsgSend. */
    uint64_t timeout = 100 * 1000 * 1000ULL;
    TimerTimeout(CLOCK_MONOTONIC, _NTO_TIMEOUT_SEND | _NTO_TIMEOUT_REPLY, NULL, &timeout, NULL);
    rc = MsgSend(coid, out, sizeof out, in, sizeof in);
    report("MsgSend timeout, no receiver", rc == -1 && errno == ETIMEDOUT, "send-blocked case only");
    ConnectDetach(coid);
    ChannelDestroy(chid);
}

int main(void)
{
    alarm(30);
    check_threads_tls_signals();
    check_memory();
    check_sockets();
    check_clocks();
    check_message_passing();
    printf("%s: %d failure(s)\n", failures ? "G0 FAILED" : "G0 PASSED", failures);
    return failures;
}
