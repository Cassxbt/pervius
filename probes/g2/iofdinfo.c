/* Can QNX's iofdinfo() recover a directory descriptor's path, so it can be
 * reopened with O_DIRECTORY and checked to be the same directory? */
#include <dirent.h>
#include <errno.h>
#include <fcntl.h>
#include <limits.h>
#include <stdio.h>
#include <string.h>
#include <sys/iomgr.h>
#include <sys/stat.h>
#include <unistd.h>

static void try(const char *path)
{
	int fd = open(path, O_RDONLY | O_CLOEXEC);
	char buf[PATH_MAX];
	int r = iofdinfo(fd, 0, NULL, buf, sizeof buf);
	if (r < 0) {
		printf("%-12s iofdinfo: %s\n", path, strerror(errno));
		return;
	}
	int re = open(buf, O_RDONLY | O_DIRECTORY | O_CLOEXEC);
	struct stat a, b;
	fstat(fd, &a);
	int same = re >= 0 && fstat(re, &b) == 0 && a.st_dev == b.st_dev && a.st_ino == b.st_ino;
	DIR *d = re >= 0 ? fdopendir(re) : NULL;
	int n = 0;
	while (d && readdir(d))
		n++;
	printf("%-12s iofdinfo=%d path=%s same-inode=%s fdopendir-entries=%d\n", path, r, buf, same ? "yes" : "NO", n);
	if (d)
		closedir(d);
	close(fd);
}

int main(void)
{
	try("/proc/boot");
	try("/tmp");
	try("/");
	try("/dev");
	chdir("/tmp");
	mkdir("reltest", 0700);
	try("reltest");
	rmdir("reltest");
	return 0;
}
