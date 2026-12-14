/* A native client of the pervius-sensor service, whichever process serves
 * it, C or Go.
 *	sensorctl [reads]      read the sensor, 1 time by default
 *	sensorctl set <mC>     set the setpoint, in thousandths of a degree
 */
#include <errno.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/dispatch.h>
#include <sys/neutrino.h>
#include "sensor.h"

/* number parses a whole decimal argument within [min, max]. */
static int number(const char *s, long min, long max, long *v) {
	char *end;
	errno = 0;
	*v = strtol(s, &end, 10);
	return errno == 0 && end != s && *end == '\0' && *v >= min && *v <= max;
}

int main(int argc, char **argv) {
	long v;
	if (argc > 3 || (argc == 3 && strcmp(argv[1], "set") != 0) ||
	    (argc == 3 && !number(argv[2], SENSOR_SETPOINT_MIN, SENSOR_SETPOINT_MAX, &v)) ||
	    (argc == 2 && !number(argv[1], 1, 1000000, &v))) {
		fprintf(stderr, "usage: sensorctl [reads] | sensorctl set <mC from %d to %d>\n", SENSOR_SETPOINT_MIN, SENSOR_SETPOINT_MAX);
		return 2;
	}
	int coid = name_open(SENSOR_NAME, 0);

	if (coid == -1) {
		perror("sensorctl: name_open " SENSOR_NAME);
		return 1;
	}
	if (argc == 3 && strcmp(argv[1], "set") == 0) {
		struct sensor_set set = { .type = SENSOR_SET, .setpoint_mc = (int32_t)v };
		if (MsgSend(coid, &set, sizeof set, NULL, 0) == -1) {
			perror("sensorctl: set");
			return 1;
		}
		printf("setpoint %d\n", set.setpoint_mc);
		return 0;
	}
	int n = argc == 2 ? (int)v : 1;
	for (int i = 0; i < n; i++) {
		struct sensor_hdr hdr = { .type = SENSOR_READ };
		struct sensor_reading r = { 0 };
		if (MsgSend(coid, &hdr, sizeof hdr, &r, sizeof r) == -1) {
			perror("sensorctl: read");
			return 1;
		}
		printf("seq %u pid %d value %.3f C setpoint %.3f C\n", r.seq, r.pid, r.value_mc / 1000.0, r.setpoint_mc / 1000.0);
	}
	name_close(coid);
	return 0;
}
