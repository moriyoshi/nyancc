/* Library half of the thread-local cross-ABI test (see tlscross_main.c). */
_Thread_local int lib_tv = 11;
_Thread_local char lib_zero[6];
extern _Thread_local int main_tv;
extern _Thread_local long long main_wide;

int lib_get(void) { return lib_tv; }
void lib_set(int v) { lib_tv = v; lib_zero[2] = (char)v; }
int lib_zero_sum(void) { int s = 0; for (int i = 0; i < 6; i++) s += lib_zero[i]; return s; }
int lib_reads_main(void) { return main_tv * 100 + (int)(main_wide & 0xff); }
int *lib_address_of_main(void) { return &main_tv; }
