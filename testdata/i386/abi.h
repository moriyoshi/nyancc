/* Declarations for the cross-ABI program: abi_m.c, abi_a.c and abi_b.c are
   compiled by nyancc or gcc -m32 in any combination and must print the same. */
#include "prelude.h"

struct S1 { char c; };
struct S8 { int a, b; };
struct S12 { int a, b, c; };
struct S20 { char t; long long a; double b; short s; };
struct Big { int v[50]; long long tail; };

struct S1 a_s1(int x);
struct S8 a_s8(int x, int y);
struct S12 a_s12(int x);
struct S20 a_s20(struct S20 in, int k);
struct Big a_big(int x);
long long a_ll(long long x, int y, long long z);
unsigned long long a_ull(unsigned long long x, unsigned y);
double a_dbl(double x, float y, int z, double w);
float a_flt(float x, float y);
int a_var(int n, ...);
double a_vard(int n, ...);
int a_cb(int (*f)(int, int), int a, int b);
int a_nine(int a, int b, int c, int d, int e, int f, int g, int h, int i);
char a_chr(char c, signed char s, unsigned char u, short h, unsigned short uh);
void a_void(int *p);

struct S1 b_s1(int x);
struct S8 b_s8(int x, int y);
struct S12 b_s12(int x);
struct S20 b_s20(struct S20 in, int k);
struct Big b_big(int x);
long long b_ll(long long x, int y, long long z);
unsigned long long b_ull(unsigned long long x, unsigned y);
double b_dbl(double x, float y, int z, double w);
float b_flt(float x, float y);
int b_var(int n, ...);
double b_vard(int n, ...);
int b_cb(int (*f)(int, int), int a, int b);
int b_nine(int a, int b, int c, int d, int e, int f, int g, int h, int i);
char b_chr(char c, signed char s, unsigned char u, short h, unsigned short uh);
void b_void(int *p);
