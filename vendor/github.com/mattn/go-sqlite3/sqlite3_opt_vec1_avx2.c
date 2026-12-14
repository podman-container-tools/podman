// Copyright (C) 2026 Yasuhiro Matsumoto <mattn.jp@gmail.com>.
//
// Use of this source code is governed by an MIT-style
// license that can be found in the LICENSE file.

//go:build sqlite_vec1 && amd64

// Like the amalgamation, disable assert() unless SQLITE_DEBUG is set.
#if !defined(NDEBUG) && !defined(SQLITE_DEBUG)
# define NDEBUG 1
#endif

// vec1.c declares the Vec1Tab typedef twice, which is only valid in C11.
#if defined(__clang__)
# pragma clang diagnostic ignored "-Wtypedef-redefinition"
#endif

// AVX2 variant of vec1. cgo cannot pass per-file CFLAGS, so the target is
// enabled with pragmas instead of -mavx2 -mfma. Whether it is actually used
// is decided at runtime in sqlite3_opt_vec1_scalar.c.
#if defined(__clang__)
# pragma clang attribute push (__attribute__((target("avx2,fma"))), apply_to=function)
# ifndef __AVX2__
#  define __AVX2__ 1
# endif
# ifndef __FMA__
#  define __FMA__ 1
# endif
#elif defined(__GNUC__)
# pragma GCC optimize("O3")
# pragma GCC target("avx2,fma")
#endif

#if defined(__GNUC__) || defined(__clang__)
# define VEC1_STATIC 1
# define VEC1SIMD AVX2
# include "sqlite3-vec1.h"
#endif

#if defined(__clang__)
# pragma clang attribute pop
#endif
