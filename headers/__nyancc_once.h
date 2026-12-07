#ifndef __NYANCC_ONCE_H
#define __NYANCC_ONCE_H

typedef struct __nyancc_once_flag { int __data; } once_flag;
#define ONCE_FLAG_INIT { 0 }
void call_once(once_flag *, void (*)(void));

#endif
