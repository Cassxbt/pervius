// G1b: spin with sentinel values in x19-x28 (x28 is Go's g register) until a signal handler
// redirects the PC to sig_landing through the ucontext. Go's async preemption and its signal
// handler both depend on reading and rewriting interrupted state this way.
	.text
	.global spin_with_sentinels
	.type spin_with_sentinels, %function
spin_with_sentinels:
	stp	x29, x30, [sp, #-96]!
	mov	x29, sp
	stp	x19, x20, [sp, #16]
	stp	x21, x22, [sp, #32]
	stp	x23, x24, [sp, #48]
	stp	x25, x26, [sp, #64]
	stp	x27, x28, [sp, #80]
	ldr	x19, =0x1919191919191919
	ldr	x20, =0x2020202020202020
	ldr	x21, =0x2121212121212121
	ldr	x22, =0x2222222222222222
	ldr	x23, =0x2323232323232323
	ldr	x24, =0x2424242424242424
	ldr	x25, =0x2525252525252525
	ldr	x26, =0x2626262626262626
	ldr	x27, =0x2727272727272727
	ldr	x28, =0x2828282828282828
	mov	x9, #1
	str	x9, [x0]
	.global spin_loop
spin_loop:
	b	spin_loop
	.global spin_loop_end
spin_loop_end:

	.global sig_landing
sig_landing:
	// The handler set x0 to a magic value and rewrote x20; everything else must be intact.
	ldr	x9, =0x1919191919191919
	cmp	x19, x9
	b.ne	1f
	ldr	x9, =0x2020beef2020beef
	cmp	x20, x9
	b.ne	1f
	ldr	x9, =0x2121212121212121
	cmp	x21, x9
	b.ne	1f
	ldr	x9, =0x2727272727272727
	cmp	x27, x9
	b.ne	1f
	ldr	x9, =0x2828282828282828
	cmp	x28, x9
	b.ne	1f
	b	2f
1:	mov	x0, #0
2:	ldp	x19, x20, [sp, #16]
	ldp	x21, x22, [sp, #32]
	ldp	x23, x24, [sp, #48]
	ldp	x25, x26, [sp, #64]
	ldp	x27, x28, [sp, #80]
	ldp	x29, x30, [sp], #96
	ret
	.ltorg
