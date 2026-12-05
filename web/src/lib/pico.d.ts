export type PicoImage = { pixels: Uint8Array; nrows: number; ncols: number; ldim: number }
export type PicoParams = { shiftfactor: number; minsize: number; maxsize: number; scalefactor: number }
export type Detection = [number, number, number, number] // row centre, column centre, size, score
export type ClassifyRegion = (r: number, c: number, s: number, pixels: Uint8Array, ldim: number) => number

export function unpack_cascade(bytes: Uint8Array): ClassifyRegion
export function run_cascade(image: PicoImage, classify: ClassifyRegion, params: PicoParams): Detection[]
export function cluster_detections(dets: Detection[], iouthreshold: number): Detection[]
export function instantiate_detection_memory(size: number): (dets: Detection[]) => Detection[]
