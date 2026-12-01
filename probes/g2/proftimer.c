/* G2 profiling-timer probe. setitimer(ITIMER_PROF) fails with EINVAL on QNX 8;
 * this checks whether a POSIX CPU-time timer can drive SIGPROF instead.
 * Mode "process": one CLOCK_PROCESS_CPUTIME_ID timer, SIGEV_SIGNAL to the process.
 * Mode "thread": each busy thread arms a CLOCK_THREAD_CPUTIME_ID timer, SIGEV_SIGNAL_THREAD.
 * Expected samples = consumed CPU time x rate; a wall-clock timer would not scale with threads. */
#include <errno.h>
#include <pthread.h>
#include <signal.h>
#include <stdatomic.h>
#include <stdio.h>
#include <string.h>
#include <sys/time.h>
#include <time.h>

#define HZ 100
#define BUSY_THREADS 2

static atomic_long hits;
static atomic_long hits_by[BUSY_THREADS];
static _Thread_local int me = -1;
static int thread_mode;

static void onprof(int sig, siginfo_t *si, void *ctx)
{
	(void)sig; (void)si; (void)ctx;
	atomic_fetch_add(&hits, 1);
	if (me >= 0)
		atomic_fetch_add(&hits_by[me], 1);
}

static double cpu(clockid_t c)
{
	struct timespec ts;
	clock_gettime(c, &ts);
	return ts.tv_sec + ts.tv_nsec / 1e9;
}

static int arm(clockid_t clk, int notify, timer_t *t)
{
	struct sigevent ev;
	memset(&ev, 0, sizeof ev);
	ev.sigev_notify = notify;
	ev.sigev_signo = SIGPROF;
	if (timer_create(clk, &ev, t) != 0) {
		printf("timer_create(clock=%d, notify=%d) failed: errno=%d %s\n", (int)clk, notify, errno, strerror(errno));
		return -1;
	}
	struct itimerspec its = { { 0, 1000000000 / HZ }, { 0, 1000000000 / HZ } };
	if (timer_settime(*t, 0, &its, NULL) != 0) {
		printf("timer_settime failed: errno=%d %s\n", errno, strerror(errno));
		return -1;
	}
	return 0;
}

static void *busy(void *arg)
{
	me = (int)(long)arg;
	timer_t t;
	if (thread_mode && arm(CLOCK_THREAD_CPUTIME_ID, SIGEV_SIGNAL_THREAD, &t) != 0)
		return NULL;
	double until = cpu(CLOCK_THREAD_CPUTIME_ID) + 1.0;
	volatile unsigned long x = 0;
	while (cpu(CLOCK_THREAD_CPUTIME_ID) < until)
		for (int i = 0; i < 10000; i++)
			x = x * 33 + 1;
	if (thread_mode)
		timer_delete(t);
	return NULL;
}

int main(int argc, char **argv)
{
	thread_mode = argc > 1 && strcmp(argv[1], "thread") == 0;

	struct itimerval it = { { 0, 10000 }, { 0, 10000 } };
	int r = setitimer(ITIMER_PROF, &it, NULL);
	printf("setitimer(ITIMER_PROF) = %d errno=%d\n", r, r ? errno : 0);

	struct sigaction sa;
	memset(&sa, 0, sizeof sa);
	sa.sa_sigaction = onprof;
	sa.sa_flags = SA_SIGINFO;
	sigaction(SIGPROF, &sa, NULL);

	timer_t pt;
	if (!thread_mode && arm(CLOCK_PROCESS_CPUTIME_ID, SIGEV_SIGNAL, &pt) != 0)
		return 1;

	double c0 = cpu(CLOCK_PROCESS_CPUTIME_ID);
	struct timespec w0, w1;
	clock_gettime(CLOCK_MONOTONIC, &w0);
	pthread_t th[BUSY_THREADS];
	for (long i = 0; i < BUSY_THREADS; i++)
		pthread_create(&th[i], NULL, busy, (void *)i);
	for (int i = 0; i < BUSY_THREADS; i++)
		pthread_join(th[i], NULL);
	clock_gettime(CLOCK_MONOTONIC, &w1);
	double used = cpu(CLOCK_PROCESS_CPUTIME_ID) - c0;
	double wall = (w1.tv_sec - w0.tv_sec) + (w1.tv_nsec - w0.tv_nsec) / 1e9;
	if (!thread_mode)
		timer_delete(pt);

	long n = atomic_load(&hits);
	printf("mode=%s cpu=%.2fs wall=%.2fs samples=%ld expected~%.0f (cpu x %d Hz)",
	       thread_mode ? "thread" : "process", used, wall, n, used * HZ, HZ);
	for (int i = 0; i < BUSY_THREADS; i++)
		printf(" t%d=%ld", i, atomic_load(&hits_by[i]));
	printf("\n");
	return n > 0 ? 0 : 2;
}
