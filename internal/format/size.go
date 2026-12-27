package format

import "math/bits"

const (
	smallestContent = ChunkSize
	smallestIndex   = ChunkSize
	indexStep       = 4
	// LargestIndex is how long the list of files can be.
	LargestIndex = 4 << 20
	cardBytes    = 4 << 10
)

// Padded is how long content is after it was made longer to hide its size. It is Padme: only the first bits of the
// length are kept, about as many as the length of the length has. That adds at most 12 percent, and 3 at a gigabyte.
func Padded(size int64) int64 {
	if size <= smallestContent {
		return smallestContent
	}

	exponent := bits.Len64(uint64(size)) - 1
	kept := bits.Len(uint(exponent))
	mask := int64(1)<<(exponent-kept) - 1

	return (size + mask) &^ mask
}

// paddedIndex has few sizes, so that it does not tell how many files there are.
func paddedIndex(size int) int {
	padded := smallestIndex
	for padded < size {
		padded *= indexStep
	}

	return padded
}
