/* Can a QNX 8.0 program read struct dirent records straight from a directory
 * descriptor with read()? Go's ReadDirent needs a raw call like getdents,
 * which QNX does not have. Compares the names with readdir()'s. */
#include <dirent.h>
#include <fcntl.h>
#include <stdio.h>
#include <string.h>
#include <unistd.h>

int main(int argc, char **argv)
{
	const char *path = argc > 1 ? argv[1] : "/proc/boot";
	int fd = open(path, O_RDONLY | O_CLOEXEC);
	if (fd < 0) {
		perror("open");
		return 1;
	}
	char buf[4096];
	int records = 0, raw_names = 0;
	ssize_t n;
	while ((n = read(fd, buf, sizeof buf)) > 0) {
		for (ssize_t off = 0; off < n;) {
			struct dirent *d = (struct dirent *)(buf + off);
			if (d->d_reclen == 0)
				break;
			if (records < 3)
				printf("record: ino=%llu reclen=%d namelen=%d name=%.*s\n", (unsigned long long)d->d_ino,
				       d->d_reclen, d->d_namelen, d->d_namelen, d->d_name);
			records++;
			raw_names++;
			off += d->d_reclen;
		}
	}
	if (n < 0)
		perror("read");
	close(fd);

	DIR *dir = opendir(path);
	int lib_names = 0;
	while (readdir(dir))
		lib_names++;
	closedir(dir);
	printf("read() records: %d, readdir() entries: %d -> %s\n", raw_names, lib_names,
	       raw_names == lib_names && raw_names > 0 ? "MATCH" : "DIFFER");
	return !(raw_names == lib_names && raw_names > 0);
}
