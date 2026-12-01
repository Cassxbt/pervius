/*
 * G1b: signal frame contract. A thread spins in assembly with sentinels in x19-x28; another
 * thread signals it. The handler must find the interrupted PC and sentinels in the ucontext,
 * then rewrite PC, x0 and x20; on return the thread must resume at the new PC with exactly
 * those changes and the other callee-saved registers intact.
 *
 * Negative control: -DG1B_BREAK skips the x20 rewrite, so the landing check must fail.
 */
#include <pthread.h>
#include <signal.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <ucontext.h>
#include <unistd.h>

uint64_t spin_with_sentinels(volatile uint64_t *ready);
extern char spin_loop[], spin_loop_end[], sig_landing[];

#define MAGIC 0x5eed5eed5eed5eedULL

/* x19 holds 0x19.., x20 holds 0x20..: the register number read as hex. */
static unsigned sentinel_byte(int reg) { return (unsigned)((reg / 10) * 16 + reg % 10); }

static volatile int pc_in_loop, sentinels_seen, sp_aligned, on_alt;
static char *alt;
enum { ALT = 64 * 1024 };

static void on_usr1(int sig, siginfo_t *si, void *ctx)
{
    (void)sig; (void)si;
    ucontext_t *uc = ctx;
    AARCH64_CPU_REGISTERS *r = &uc->uc_mcontext.cpu;
    char frame;

    uintptr_t pc = AARCH64_GET_REGIP(r);
    pc_in_loop = pc >= (uintptr_t)spin_loop && pc < (uintptr_t)spin_loop_end;
    sentinels_seen = 1;
    for (int i = 19; i <= 28; i++)
        sentinels_seen &= r->gpr[i] == 0x0101010101010101ULL * (uint64_t)sentinel_byte(i);
    sp_aligned = (AARCH64_GET_REGSP(r) & 15) == 0;
    on_alt = &frame >= alt && &frame < alt + ALT;

    r->gpr[0] = MAGIC;
#ifndef G1B_BREAK
    r->gpr[20] = 0x2020beef2020beefULL;
#endif
    AARCH64_SET_REGIP(r, (uintptr_t)sig_landing);
}

static volatile uint64_t ready, result;

static void *spinner(void *arg)
{
    (void)arg;
    stack_t ss = { .ss_sp = alt, .ss_size = ALT };
    sigaltstack(&ss, NULL);
    result = spin_with_sentinels(&ready);
    return NULL;
}

static int failures;
static void check(const char *name, int ok, const char *detail)
{
    printf("%s %-38s %s\n", ok ? "PASS" : "FAIL", name, detail);
    failures += !ok;
}

int main(void)
{
    alarm(10);
    alt = malloc(ALT);
    struct sigaction sa;
    memset(&sa, 0, sizeof sa);
    sa.sa_sigaction = on_usr1;
    sa.sa_flags = SA_SIGINFO | SA_ONSTACK;
    sigaction(SIGUSR1, &sa, NULL);

    pthread_t t;
    if (pthread_create(&t, NULL, spinner, NULL) != 0)
        return 99;
    while (!ready)
        usleep(1000);
    usleep(20000);
    int sent = pthread_kill(t, SIGUSR1) == 0;
    pthread_join(t, NULL);

    check("signal delivered to spinning thread", sent, "pthread_kill");
    check("ucontext PC inside interrupted loop", pc_in_loop, "elr points into spin_loop");
    check("ucontext holds x19-x28 sentinels", sentinels_seen, "x28 = Go's g register");
    check("ucontext SP 16-byte aligned", sp_aligned, "gpr[31]");
    check("handler ran on sigaltstack", on_alt, "SA_ONSTACK");
    check("rewritten PC/x0/x20 take effect", result == MAGIC,
          "resumed at sig_landing, x20 changed, x19/x21/x27/x28 intact");
    printf("%s: %d failure(s)\n", failures ? "G1b FAILED" : "G1b PASSED", failures);
    return failures;
}
