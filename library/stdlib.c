/* C23 interfaces absent from older Linux C libraries. */
typedef __SIZE_TYPE__ size_t;
void free(void *);

void free_sized(void *ptr, size_t size) {
    (void)size;
    free(ptr);
}

void free_aligned_sized(void *ptr, size_t alignment, size_t size) {
    (void)alignment;
    (void)size;
    free(ptr);
}
