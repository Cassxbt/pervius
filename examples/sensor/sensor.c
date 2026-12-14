/* A native QNX service: a simulated temperature sensor that drifts toward a
 * setpoint. Clients find it by name (name_open "pervius-sensor") and send
 * SENSOR_READ or SENSOR_SET. SIGUSR1 makes it stop answering for 5 seconds,
 * to show what a client sees when a service hangs.
 *	sensor &
 */
#include <errno.h>
#include <signal.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <unistd.h>
#include <sys/dispatch.h>
#include <sys/iomsg.h>
#include <sys/neutrino.h>
#include "sensor.h"

static volatile sig_atomic_t hang;

static void on_usr1(int sig) { (void)sig; hang = 1; }

int main(void) {
	union {
		struct _pulse     pulse;
		struct sensor_hdr hdr;
		struct sensor_set set;
	} msg;
	struct sensor_reading r = { .pid = getpid(), .value_mc = 20000, .setpoint_mc = 20000 };
	struct sigaction sa = { .sa_handler = on_usr1 };
	name_attach_t *attach;

	sigaction(SIGUSR1, &sa, NULL);
	attach = name_attach(NULL, SENSOR_NAME, 0);
	if (attach == NULL) {
		perror("sensor: name_attach");
		return 1;
	}
	printf("sensor: pid %d serving %s\n", r.pid, SENSOR_NAME);
	fflush(stdout);
	for (;;) {
		rcvid_t rcvid;
		struct _msg_info info;

		if (hang) {
			printf("sensor: not answering for 5 s\n");
			fflush(stdout);
			sleep(5);
			hang = 0;
		}
		rcvid = MsgReceive(attach->chid, &msg, sizeof msg, &info);
		if (rcvid == -1) {
			if (errno == EINTR)
				continue;
			perror("sensor: MsgReceive");
			return 1;
		}
		if (rcvid == 0) {
			if (msg.pulse.code == _PULSE_CODE_DISCONNECT)
				ConnectDetach(msg.pulse.scoid);
			continue;
		}
		if (info.srcmsglen < (ssize_t)sizeof msg.hdr) {
			MsgError(rcvid, EINVAL);
			continue;
		}
		switch (msg.hdr.type) {
		case _IO_CONNECT:
			MsgReply(rcvid, EOK, NULL, 0);
			break;
		case SENSOR_READ:
			r.seq++;
			/* Wider arithmetic: the difference of two int32s can overflow. */
			r.value_mc += (int32_t)(((int64_t)r.setpoint_mc - r.value_mc) / 8) + (int32_t)(rand() % 201) - 100;
			MsgReply(rcvid, EOK, &r, sizeof r);
			break;
		case SENSOR_SET:
			if (info.srcmsglen < (ssize_t)sizeof msg.set) {
				MsgError(rcvid, EINVAL);
				break;
			}
			if (msg.set.setpoint_mc < SENSOR_SETPOINT_MIN || msg.set.setpoint_mc > SENSOR_SETPOINT_MAX) {
				MsgError(rcvid, ERANGE);
				break;
			}
			r.setpoint_mc = msg.set.setpoint_mc;
			MsgReply(rcvid, EOK, NULL, 0);
			break;
		default:
			MsgError(rcvid, ENOSYS);
		}
	}
}
