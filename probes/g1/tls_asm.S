// The access sequence Go's runtime would use for its g slot: TPIDR_EL0 plus a local-exec
// offset resolved by the static linker. g1a.c checks it against the compiler's own __thread.
	.section .tbss,"awT",@nobits
	.align 3
	.global asm_tls_slot
asm_tls_slot:
	.zero 8

	.text
	.global asm_tls_addr
	.type asm_tls_addr, %function
asm_tls_addr:
	mrs	x0, tpidr_el0
	add	x0, x0, #:tprel_hi12:asm_tls_slot, lsl #12
	add	x0, x0, #:tprel_lo12_nc:asm_tls_slot
	ret

	.global asm_tls_store
	.type asm_tls_store, %function
asm_tls_store:
	mrs	x1, tpidr_el0
	add	x1, x1, #:tprel_hi12:asm_tls_slot, lsl #12
	add	x1, x1, #:tprel_lo12_nc:asm_tls_slot
	str	x0, [x1]
	ret
