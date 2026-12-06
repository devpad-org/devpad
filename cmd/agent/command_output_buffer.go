package main

import "unicode/utf8"

func newCommandOutputBuffer(max int) *commandOutputBuffer {
	if max <= 0 {
		max = maxManagedCommandOutput
	}
	return &commandOutputBuffer{
		max:    max,
		notify: make(chan struct{}),
	}
}

func (b *commandOutputBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	written := len(p)
	end := b.next + int64(written)
	if written >= b.max {
		b.data = append(b.data[:0], p[written-b.max:]...)
		b.start = end - int64(b.max)
		b.next = end
		b.signalLocked()
		return written, nil
	}

	b.data = append(b.data, p...)
	if len(b.data) > b.max {
		drop := len(b.data) - b.max
		copy(b.data, b.data[drop:])
		b.data = b.data[:b.max]
		b.start += int64(drop)
	}
	b.next = end
	b.signalLocked()
	return written, nil
}

func (b *commandOutputBuffer) snapshot(cursor int64, maxBytes int) (output string, effectiveCursor, nextCursor int64, truncated, hasMore bool, notify <-chan struct{}) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if cursor < b.start {
		cursor = b.start
		truncated = true
	}
	if cursor > b.next {
		cursor = b.next
	}
	if maxBytes <= 0 {
		maxBytes = defaultCommandReadBytes
	}

	offset := int(cursor - b.start)
	if truncated {
		// Where the buffer now starts may be inside a character.
		for skip := 0; skip < utf8.UTFMax-1 && offset < len(b.data) && !utf8.RuneStart(b.data[offset]); skip++ {
			offset++
			cursor++
		}
	}
	available := len(b.data) - offset
	if available < 0 {
		available = 0
	}
	size := available
	if size > maxBytes {
		size = maxBytes
		// A read that stops short ends before a character it would cut,
		// whose bytes the next read starts with.
		size = runeAlignedEnd(b.data[offset:offset+available], size)
	}

	chunk := b.data[offset : offset+size]
	nextCursor = cursor + int64(size)
	hasMore = nextCursor < b.next
	return string(chunk), cursor, nextCursor, truncated, hasMore, b.notify
}

// runeAlignedEnd is size, or less where data[:size] ends partway through a
// character, so that a read cut there leaves the whole character to the
// next. It never returns 0, so that a read always moves on, even past
// bytes that are no character at all.
func runeAlignedEnd(data []byte, size int) int {
	for back := 1; back < utf8.UTFMax && back < size; back++ {
		start := size - back
		if !utf8.RuneStart(data[start]) {
			continue
		}
		if !utf8.FullRune(data[start:size]) && utf8.FullRune(data[start:]) {
			return start
		}
		break
	}
	return size
}

func (b *commandOutputBuffer) nextCursor() int64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.next
}

func (b *commandOutputBuffer) signal() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.signalLocked()
}

func (b *commandOutputBuffer) signalLocked() {
	close(b.notify)
	b.notify = make(chan struct{})
}
