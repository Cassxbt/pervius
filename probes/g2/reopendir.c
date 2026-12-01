/* QNX's fdopendir needs a descriptor opened with O_DIRECTORY; os.Open does
 * not pass it. Which ways get an O_DIRECTORY descriptor for the same
 * directory from a plain one? */
#include <dirent.h>
#include <errno.h>
#include <fcntl.h>
#include <stdio.h>
#include <string.h>
#include <unistd.h>

static int count(int fd, const char *how)
{
	DIR *d = fdopendir(fd);
	if (!d) {
		printf("%-40s fdopendir: %s\n", how, strerror(errno));
		return -1;
	}
	int n = 0;
	while (readdir(d))
		n++;
	closedir(d);
	printf("%-40s fdopendir ok, %d entries\n", how, n);
	return n;
}

int main(void)
{
	const char *path = "/proc/boot";
	count(open(path, O_RDONLY | O_CLOEXEC), "plain open");
	count(open(path, O_RDONLY | O_DIRECTORY | O_CLOEXEC), "open with O_DIRECTORY");

	int plain = open(path, O_RDONLY | O_CLOEXEC);
	int re = openat(plain, ".", O_RDONLY | O_DIRECTORY | O_CLOEXEC);
	if (re < 0)
		printf("%-40s openat: %s\n", "openat(plain fd, \".\", O_DIRECTORY)", strerror(errno));
	else
		count(re, "openat(plain fd, \".\", O_DIRECTORY)");
	close(plain);
	return 0;
}
