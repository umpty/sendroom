export const chunkBytes = 64 * 1024;
export const sealedBytes = chunkBytes + 16;

const indexSteps = [1, 4, 16, 64].map((step) => step * chunkBytes);

/** Padme: the length keeps about as many bits as the length of the length has. */
export function padded(size: number): number {
  if (size <= chunkBytes) {
    return chunkBytes;
  }
  const exponent = Math.floor(Math.log2(size));
  const kept = Math.floor(Math.log2(exponent)) + 1;
  const step = 2 ** (exponent - kept);
  return Math.ceil(size / step) * step;
}

/** How long the text of a list of files is made. It has few lengths, so that it says little. */
export function paddedIndex(size: number): number | undefined {
  return indexSteps.find((step) => size <= step);
}
