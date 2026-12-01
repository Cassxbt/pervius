/*
 * G1a: Go keeps g in a TLS slot reached as TPIDR_EL0 + a link-time offset (local-exec).
 * Prove that sequence, written in assembly, addresses the same per-thread storage that
 * QNX's compiler and loader give C, in 16 simultaneously live threads and in signal handlers.
 */
#include <pthread.h>
#include <semaphore.h>
#include <signal.h>
#include <stdint.h>
#include <stdio.h>
#include <string.h>
#include <time.h>
#include <unistd.h>

extern __thread uint64_t asm_tls_slot;
uintptr_t asm_tls_addr(void);
void asm_tls_store(uint64_t v);

enum { WORKERS = 16 };

struct worker {
    pthread_t thread;
    uint64_t id;
    uintptr_t asm_addr, c_addr, tp;
    uint64_t seen_in_handler;
    sem_t signalled;
};

static struct worker workers[WORKERS];
static pthread_barrier_t live, done;
static pthread_key_t self_key;
static int failures;

static void check(const char *name, int ok, const char *detail)
{
    printf("%s %-36s %s\n", ok ? "PASS" : "FAIL", name, detail);
    failures += !ok;
}

static void on_usr1(int sig)
{
    (void)sig;
    struct worker *w = pthread_getspecific(self_key);
    w->seen_in_handler = *(uint64_t *)asm_tls_addr();
    sem_post(&w->signalled);
}

static void *worker_main(void *arg)
{
    struct worker *w = arg;
    uintptr_t tp;
    pthread_setspecific(self_key, w);
    __asm__ volatile("mrs %0, tpidr_el0" : "=r"(tp));
    w->tp = tp;
    asm_tls_store(w->id);
    w->asm_addr = asm_tls_addr();
    w->c_addr = (uintptr_t)&asm_tls_slot;
    pthread_barrier_wait(&live);
    pthread_barrier_wait(&done);
    return NULL;
}

int main(void)
{
    alarm(20);
    signal(SIGUSR1, on_usr1);
    pthread_key_create(&self_key, NULL);
    pthread_barrier_init(&live, NULL, WORKERS + 1);
    pthread_barrier_init(&done, NULL, WORKERS + 1);
    for (int i = 0; i < WORKERS; i++) {
        workers[i].id = 0x600d0000u + (uint64_t)i;
        sem_init(&workers[i].signalled, 0, 0);
        if (pthread_create(&workers[i].thread, NULL, worker_main, &workers[i]) != 0)
            return 99;
    }
    pthread_barrier_wait(&live);

    int same = 1, distinct_tp = 1, distinct_slot = 1, values = 1, handler = 1;
    for (int i = 0; i < WORKERS; i++) {
        struct worker *w = &workers[i];
        same &= w->asm_addr == w->c_addr;
        values &= *(uint64_t *)w->asm_addr == w->id;
        for (int j = i + 1; j < WORKERS; j++) {
            distinct_tp &= w->tp != workers[j].tp;
            distinct_slot &= w->asm_addr != workers[j].asm_addr;
        }
        struct timespec t;
        clock_gettime(CLOCK_REALTIME, &t);
        t.tv_sec += 2;
        handler &= pthread_kill(w->thread, SIGUSR1) == 0 && sem_timedwait(&w->signalled, &t) == 0 &&
                   w->seen_in_handler == w->id;
    }
    pthread_barrier_wait(&done);
    for (int i = 0; i < WORKERS; i++)
        pthread_join(workers[i].thread, NULL);

    char d[96];
    snprintf(d, sizeof d, "slot = tp + %#lx", (unsigned long)(workers[0].asm_addr - workers[0].tp));
    check("asm local-exec == C __thread address", same, d);
    check("TPIDR_EL0 differs per live thread", distinct_tp, "16 threads");
    check("asm slot distinct per live thread", distinct_slot, "16 threads");
    check("asm store visible through C", values, "value written by asm, read via C address");
    check("asm TLS read inside signal handler", handler, "each targeted thread sees its own g slot");
    printf("%s: %d failure(s)\n", failures ? "G1a FAILED" : "G1a PASSED", failures);
    return failures;
}
