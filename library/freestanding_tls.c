/* Initial-thread TLS for static ELF Linux executables (ELF64 and, on 386, ELF32).  The mapping helper
   returns zero-filled memory, and the set helper installs the thread pointer. */
void *__nyancc_freestanding_tls_map(unsigned long bytes);
int __nyancc_freestanding_tls_set(void *tp);

#ifdef __ILP32__
/* Elf32_Phdr */
struct nyancc_tls_phdr {
    unsigned int type;
    unsigned long offset;
    unsigned long vaddr;
    unsigned long paddr;
    unsigned long filesz;
    unsigned long memsz;
    unsigned int flags;
    unsigned long align;
};
#else
/* Elf64_Phdr */
struct nyancc_tls_phdr {
    unsigned int type;
    unsigned int flags;
    unsigned long offset;
    unsigned long vaddr;
    unsigned long paddr;
    unsigned long filesz;
    unsigned long memsz;
    unsigned long align;
};
#endif

int __nyancc_freestanding_tls_init(const unsigned long *initial_stack) {
    const unsigned long max = ~0UL;
    const unsigned long *p;
    const struct nyancc_tls_phdr *tls = 0;
    unsigned long phdr = 0, phent = 0, phnum = 0;
    unsigned long i, align, mask, extra, size, base, tp, block;
    unsigned char *dst;
    const unsigned char *src;

    if (!initial_stack || initial_stack[0] > (max / sizeof(unsigned long)) - 2)
        return 1;
    p = initial_stack + 1 + initial_stack[0];
    if (*p++ != 0)
        return 1;
    while (*p)
        ++p;
    ++p;
    while (p[0]) {
        if (p[0] == 3) phdr = p[1];       /* AT_PHDR */
        else if (p[0] == 4) phent = p[1]; /* AT_PHENT */
        else if (p[0] == 5) phnum = p[1]; /* AT_PHNUM */
        p += 2;
    }
    if (!phdr || phent != sizeof(struct nyancc_tls_phdr) || !phnum ||
        phnum > (max - phdr) / phent)
        return 1;
    for (i = 0; i < phnum; ++i) {
        const struct nyancc_tls_phdr *h = (const struct nyancc_tls_phdr *)(phdr + i * phent);
        if (h->type == 7) { /* PT_TLS */
            if (tls)
                return 1;
            tls = h;
        }
    }
    if (!tls)
        return 0;
    if (tls->filesz > tls->memsz || tls->filesz > max - tls->vaddr)
        return 1;
    align = tls->align;
    if (align <= 1)
        align = 1;
    else if (align & (align - 1))
        return 1;
    mask = align - 1;
    /* TP must satisfy both the TLS alignment and the ABI's 16-byte alignment. */
    if (align < 16)
        align = 16;
#ifdef __NYANCC_FREESTANDING_TLS_VARIANT_II
    extra = (0UL - tls->memsz - tls->vaddr) & mask;
    if (tls->memsz > max - extra)
        return 1;
    extra += tls->memsz; /* distance from TP to the first TLS byte */
    if (extra > max - 16 || extra + 16 > max - (align - 1))
        return 1;
    size = extra + 16 + align - 1;
#else
    extra = (tls->vaddr - 16) & mask;
    if (extra > max - 16 || tls->memsz > max - (16 + extra) ||
        16 + extra + tls->memsz > max - (align - 1))
        return 1;
    size = 16 + extra + tls->memsz + align - 1;
#endif
    base = (unsigned long)__nyancc_freestanding_tls_map(size);
    if (!base || base > max - size)
        return 1;
#ifdef __NYANCC_FREESTANDING_TLS_VARIANT_II
    tp = (base + extra + align - 1) & ~(align - 1);
    block = tp - extra;
    ((unsigned long *)tp)[0] = tp;
    ((unsigned long *)tp)[1] = 0;
#else
    tp = (base + align - 1) & ~(align - 1);
    block = tp + 16 + extra;
    ((unsigned long *)tp)[0] = 0;
    ((unsigned long *)tp)[1] = 0;
#endif
    dst = (unsigned char *)block;
    src = (const unsigned char *)tls->vaddr;
    for (i = 0; i < tls->filesz; ++i)
        dst[i] = src[i];
    return __nyancc_freestanding_tls_set((void *)tp) != 0;
}
