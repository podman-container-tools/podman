//go:build (linux || freebsd) && cgo

#include <errno.h>
#include "rlimit.h"

static struct rlimit original_nofile;
static int original_nofile_error;

void
podman_save_original_nofile(void)
{
  if (getrlimit (RLIMIT_NOFILE, &original_nofile) < 0)
    original_nofile_error = errno;
}

int
podman_get_original_nofile(struct rlimit *limit)
{
  *limit = original_nofile;
  return original_nofile_error;
}

int
podman_restore_original_nofile(void)
{
  if (original_nofile_error)
    {
      errno = original_nofile_error;
      return -1;
    }
  return setrlimit (RLIMIT_NOFILE, &original_nofile);
}
