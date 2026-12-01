/* Does utimensat keep nanoseconds with and without AT_SYMLINK_NOFOLLOW,
 * relative to AT_FDCWD and to an O_DIRECTORY descriptor? */
#include <fcntl.h>
#include <stdio.h>
#include <sys/stat.h>
#include <unistd.h>

static void try(int dirfd, const char *name, int flag, const char *label) {
	struct timespec ts[2] = {{1700000000, 123456789}, {1700000001, 987654321}};
	struct stat st;
	int r = utimensat(dirfd, name, ts, flag);
	lstat("utprobe/f", &st);
	printf("%-32s r=%d atime=%ld.%09ld mtime=%ld.%09ld\n", label, r,
	    (long)st.st_atim.tv_sec, st.st_atim.tv_nsec, (long)st.st_mtim.tv_sec, st.st_mtim.tv_nsec);
}

int main(void) {
	mkdir("utprobe", 0700);
	close(open("utprobe/f", O_CREAT | O_WRONLY, 0600));
	int d = open("utprobe", O_RDONLY | O_DIRECTORY);
	try(AT_FDCWD, "utprobe/f", 0, "AT_FDCWD, flag 0");
	try(AT_FDCWD, "utprobe/f", AT_SYMLINK_NOFOLLOW, "AT_FDCWD, NOFOLLOW");
	try(d, "f", 0, "dirfd, flag 0");
	try(d, "f", AT_SYMLINK_NOFOLLOW, "dirfd, NOFOLLOW");
	unlink("utprobe/f");
	rmdir("utprobe");
	return 0;
}
