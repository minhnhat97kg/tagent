/*
 * pico.js, vendored from https://github.com/nenadmarkus/picojs (commit afffa50ec4134a47005f2cbf8112eaa69f65f37e),
 * which is released under the MIT license; the notice follows.
 *
 * The MIT License
 *
 * Copyright (c) 2013 Nenad Markus
 *
 * Permission is hereby granted, free of charge, to any person obtaining a copy
 * of this software and associated documentation files (the "Software"), to deal
 * in the Software without restriction, including without limitation the rights
 * to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
 * copies of the Software, and to permit persons to whom the Software is
 * furnished to do so, subject to the following conditions:
 *
 * The above copyright notice and this permission notice shall be included in
 * all copies or substantial portions of the Software.
 *
 * THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
 * IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
 * FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
 * AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
 * LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
 * OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN
 * THE SOFTWARE.
 */

// The cascade file starts with 8 bytes of version and learning data. Then come the tree depth, the tree count,
// the binary tests, the leaf predictions and one threshold per tree.
export function unpack_cascade(bytes) {
  const dview = new DataView(new ArrayBuffer(4))
  let p = 8
  dview.setUint8(0, bytes[p + 0]); dview.setUint8(1, bytes[p + 1]); dview.setUint8(2, bytes[p + 2]); dview.setUint8(3, bytes[p + 3])
  const tdepth = dview.getInt32(0, true)
  p += 4
  dview.setUint8(0, bytes[p + 0]); dview.setUint8(1, bytes[p + 1]); dview.setUint8(2, bytes[p + 2]); dview.setUint8(3, bytes[p + 3])
  const ntrees = dview.getInt32(0, true)
  p += 4
  const tcodes_ls = []
  const tpreds_ls = []
  const thresh_ls = []
  for (let t = 0; t < ntrees; ++t) {
    Array.prototype.push.apply(tcodes_ls, [0, 0, 0, 0])
    Array.prototype.push.apply(tcodes_ls, bytes.slice(p, p + 4 * Math.pow(2, tdepth) - 4))
    p += 4 * Math.pow(2, tdepth) - 4
    for (let i = 0; i < Math.pow(2, tdepth); ++i) {
      dview.setUint8(0, bytes[p + 0]); dview.setUint8(1, bytes[p + 1]); dview.setUint8(2, bytes[p + 2]); dview.setUint8(3, bytes[p + 3])
      tpreds_ls.push(dview.getFloat32(0, true))
      p += 4
    }
    dview.setUint8(0, bytes[p + 0]); dview.setUint8(1, bytes[p + 1]); dview.setUint8(2, bytes[p + 2]); dview.setUint8(3, bytes[p + 3])
    thresh_ls.push(dview.getFloat32(0, true))
    p += 4
  }
  const tcodes = new Int8Array(tcodes_ls)
  const tpreds = new Float32Array(tpreds_ls)
  const thresh = new Float32Array(thresh_ls)
  return function classify_region(r, c, s, pixels, ldim) {
    r = 256 * r
    c = 256 * c
    let root = 0
    let o = 0.0
    const pow2tdepth = Math.pow(2, tdepth) >> 0
    for (let i = 0; i < ntrees; ++i) {
      let idx = 1
      for (let j = 0; j < tdepth; ++j) {
        // >> 8 is integer division here, which matters for speed
        idx = 2 * idx + (pixels[((r + tcodes[root + 4 * idx + 0] * s) >> 8) * ldim + ((c + tcodes[root + 4 * idx + 1] * s) >> 8)] <= pixels[((r + tcodes[root + 4 * idx + 2] * s) >> 8) * ldim + ((c + tcodes[root + 4 * idx + 3] * s) >> 8)])
      }
      o += tpreds[pow2tdepth * i + idx - pow2tdepth]
      if (o <= thresh[i]) return -1
      root += 4 * pow2tdepth
    }
    return o - thresh[ntrees - 1]
  }
}

export function run_cascade(image, classify_region, params) {
  const { pixels, nrows, ncols, ldim } = image
  const { shiftfactor, minsize, maxsize, scalefactor } = params
  let scale = minsize
  const detections = []
  while (scale <= maxsize) {
    const step = Math.max(shiftfactor * scale, 1) >> 0
    const offset = (scale / 2 + 1) >> 0
    for (let r = offset; r <= nrows - offset; r += step) {
      for (let c = offset; c <= ncols - offset; c += step) {
        const q = classify_region(r, c, scale, pixels, ldim)
        if (q > 0.0) detections.push([r, c, scale, q])
      }
    }
    scale *= scalefactor
  }
  return detections
}

// Non-maximum suppression: average the overlapping detections into one face each.
export function cluster_detections(dets, iouthreshold) {
  dets.sort((a, b) => b[3] - a[3])
  const iou = (d1, d2) => {
    const [r1, c1, s1] = d1
    const [r2, c2, s2] = d2
    const overr = Math.max(0, Math.min(r1 + s1 / 2, r2 + s2 / 2) - Math.max(r1 - s1 / 2, r2 - s2 / 2))
    const overc = Math.max(0, Math.min(c1 + s1 / 2, c2 + s2 / 2) - Math.max(c1 - s1 / 2, c2 - s2 / 2))
    return overr * overc / (s1 * s1 + s2 * s2 - overr * overc)
  }
  const assignments = new Array(dets.length).fill(0)
  const clusters = []
  for (let i = 0; i < dets.length; ++i) {
    if (assignments[i] != 0) continue
    let r = 0.0, c = 0.0, s = 0.0, q = 0.0, n = 0
    for (let j = i; j < dets.length; ++j) {
      if (iou(dets[i], dets[j]) > iouthreshold) {
        assignments[j] = 1
        r += dets[j][0]; c += dets[j][1]; s += dets[j][2]; q += dets[j][3]; n += 1
      }
    }
    clusters.push([r / n, c / n, s / n, q])
  }
  return clusters
}

// A circular buffer of the last `size` frames' detections, so one missed frame does not drop the face.
export function instantiate_detection_memory(size) {
  let n = 0
  const memory = Array.from({ length: size }, () => [])
  return function update_memory(dets) {
    memory[n] = dets
    n = (n + 1) % memory.length
    return memory.flat()
  }
}
