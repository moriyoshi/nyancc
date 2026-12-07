#include <stddef.h>
#include <stdint.h>

size_t memalignment(const void *ptr) {
    uintptr_t address = (uintptr_t)ptr;
    return address & (0UL - address);
}
