/* Messages of the pervius-sensor service. Every message starts with a
 * uint16_t type at or above 0x200; QNX uses the types below. */
#ifndef SENSOR_H
#define SENSOR_H

#include <stdint.h>

#define SENSOR_NAME "pervius-sensor"

#define SENSOR_READ 0x200 /* struct sensor_hdr; reply struct sensor_reading */
#define SENSOR_SET  0x201 /* struct sensor_set; reply status 0, or ERANGE */

/* The setpoints the service accepts, in thousandths of a degree Celsius. */
#define SENSOR_SETPOINT_MIN (-100000)
#define SENSOR_SETPOINT_MAX 200000

struct sensor_hdr {
	uint16_t type;
	uint16_t zero;
};

struct sensor_set {
	uint16_t type;
	uint16_t zero;
	int32_t  setpoint_mc; /* thousandths of a degree Celsius */
};

struct sensor_reading {
	uint32_t seq;         /* reads answered by this process, from 1 */
	int32_t  pid;         /* changes when the service restarts */
	int32_t  value_mc;
	int32_t  setpoint_mc;
};

#endif
