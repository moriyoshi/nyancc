/* struct timespec, shared by <time.h> and <threads.h> (which must not
   declare the rest of <time.h>). tv_sec has the type of time_t. The guards
   are glibc's, so that its own headers do not declare the structure again. */
#ifndef __NYANCC_TIMESPEC_H
#define __NYANCC_TIMESPEC_H

#ifndef __timespec_defined
#define __timespec_defined 1
#endif
#ifndef _STRUCT_TIMESPEC
#define _STRUCT_TIMESPEC 1
#endif
struct timespec { long tv_sec; long tv_nsec; };

#endif
