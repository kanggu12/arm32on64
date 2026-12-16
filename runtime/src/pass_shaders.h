// The shaders of the passes over a finished frame (passes.cpp). The filters are written for a fragment shader after the
// published ones; docs/THIRD_PARTY_NOTICES.md has their authors' notices:
//   FidelityFX Super Resolution 1 (AMD): EASU, which enlarges along edges, and RCAS, which sharpens
//   Image Scaling (NVIDIA): enlarges along edges and sharpens at once
//   FXAA 3.11 (NVIDIA) and SMAA (Jimenez and others): smooth the stairs on slanted edges
//
// In the language of OpenGL ES 3 where the context has it, else in OpenGL ES 2's, which the shaders that say so cannot be
// in. They read their source in two ways: READ at any place, by the texture's filter, and FETCH a single pixel, by the
// place of its middle in pixels. The filters take a step of one in 255 for an edge where all else is flat, and a linear
// read at a pixel's middle can be off by that much. Each shader ends in put(), which also changes the colours where the
// pass is the frame's last one and the settings ask for it.
#pragma once

namespace arm32 {

// What each language calls the same things by.
#define ARM32_VERTEX_BODY                                                      \
    "uniform vec4 u_from;\n"                                                   \
    "void main() {\n"                                                          \
    "  gl_Position = vec4(a_pos * 2.0 - 1.0, 0.0, 1.0);\n"                     \
    "  v_at = u_from.xy + a_pos * u_from.zw;\n"                                \
    "}\n"
constexpr const char* kVertex = "attribute vec2 a_pos;\nvarying highp vec2 v_at;\n" ARM32_VERTEX_BODY;
constexpr const char* kVertex3 = "#version 300 es\nin vec2 a_pos;\nout highp vec2 v_at;\n" ARM32_VERTEX_BODY;

// In front of each fragment shader. Positions need more than mediump's ten bits on a screen's width: without highp there
// the copying pass does not build, and the app draws into its window (own_frame.cpp).
constexpr const char* kHead =
    "precision highp float;\n"
    "varying highp vec2 v_at;\n"
    "#define READ texture2D\n"
    "#define FETCH(from, at) texture2D(from, (at) * u_size.zw)\n"
    "#define o_colour gl_FragColor\n";
constexpr const char* kHead3 =
    "#version 300 es\n"
    "precision highp float;\n"
    "precision highp int;\n"
    "in vec2 v_at;\n"
    "out vec4 o_colour;\n"
    "#define READ(from, at) textureLod(from, at, 0.0)\n"
    "#define FETCH(from, at) texelFetch(from, clamp(ivec2(at), ivec2(0), ivec2(u_size.xy) - 1), 0)\n";
// The source, and its size in pixels with one over it.
constexpr const char* kSource =
    "uniform sampler2D u_source;\n"
    "uniform vec4 u_size;\n";
constexpr const char* kPut = "void put(vec4 c) { o_colour = c; }\n";
// Brightness, contrast and saturation in one: each colour out of all three (picture.h).
constexpr const char* kPutTinted =
    "uniform vec4 u_tint[3];\n"
    "void put(vec4 c) {\n"
    "  vec4 v = vec4(c.rgb, 1.0);\n"
    "  o_colour = vec4(dot(u_tint[0], v), dot(u_tint[1], v), dot(u_tint[2], v), c.a);\n"
    "}\n";

// As the texture's own filter gives it.
constexpr const char* kCopy = "void main() { put(READ(u_source, v_at)); }\n";

// To fewer pixels, from one to two source pixels a side for each: the mean of the source under the pixel, each source
// pixel by how much of it is there. Up to three a side, which two linear reads a side take: the first between the pixel
// the area starts in and the next one, the second between that and the one it ends in.
constexpr const char* kReduce =
    "uniform vec2 u_area;\n"  // the area's sides, in source pixels
    "void main() {\n"
    "  vec2 low = v_at * u_size.xy - 0.5 * u_area, high = low + u_area;\n"
    "  vec2 middle = floor(low) + 1.0;\n"
    // What the area has of the first pixel, of the second, and of the third.
    "  vec2 first = middle - low, last = max(high - middle - 1.0, 0.0), second = u_area - first - last;\n"
    // The whole second pixel goes with the first; a linear read is at the place between the two that weighs them so.
    "  vec2 near = first + second;\n"
    "  vec2 a = (middle - 0.5 + second / near) * u_size.zw, b = (middle + 1.5) * u_size.zw;\n"
    "  vec2 wa = near / u_area, wb = last / u_area;\n"
    "  put(READ(u_source, a) * wa.x * wa.y + READ(u_source, vec2(b.x, a.y)) * wb.x * wa.y +\n"
    "      READ(u_source, vec2(a.x, b.y)) * wa.x * wb.y + READ(u_source, b) * wb.x * wb.y);\n"
    "}\n";

// ---- FSR 1: EASU

// Each pixel is the mean of twelve around its place in the source, weighed by a window that is stretched along the edge
// found there and narrowed across it.
constexpr const char* kEasu =
    // Twice the brightness, near enough, for the edges.
    "float light(vec3 c) { return c.g + 0.5 * (c.r + c.b); }\n"
    // Adds the direction and the strength of the edge through pixel `m`, by how near the place is to it: up, left, right
    // and down of it are the others.
    "void edge(inout vec2 way, inout float strength, float near, float u, float l, float m, float r, float d) {\n"
    "  vec2 slope = vec2(r - l, d - u);\n"
    // One where the brightness goes on in the same way, less where it turns back, as it does in thin lines.
    "  vec2 most = max(vec2(abs(r - m), abs(d - m)), vec2(abs(m - l), abs(m - u)));\n"
    "  vec2 kept = clamp(abs(slope) / max(most, 1.0 / 32768.0), 0.0, 1.0);\n"
    "  way += slope * near;\n"
    "  strength += dot(kept * kept, vec2(near));\n"
    "}\n"
    // Adds the pixel `c`, `off` away from the place.
    "void tap(inout vec4 sum, vec2 off, vec2 way, vec2 stretch, float lobe, float end, vec3 c) {\n"
    "  vec2 v = vec2(dot(off, way), dot(off, vec2(-way.y, way.x))) * stretch;\n"
    "  float d = min(dot(v, v), end);\n"
    // A Lanczos window with two lobes, without its sines.
    "  float b = 0.4 * d - 1.0, a = lobe * d - 1.0;\n"
    "  float w = (1.5625 * b * b - 0.5625) * a * a;\n"
    "  sum += vec4(c * w, w);\n"
    "}\n"
    "vec3 pixel(vec2 at) { return FETCH(u_source, at).rgb; }\n"
    "void main() {\n"
    "  vec2 at = v_at * u_size.xy - 0.5, whole = floor(at), p = at - whole;\n"
    "  whole += 0.5;\n"
    // The twelve, f the one up left of the place:   b c
    //                                             e f g h
    //                                             i j k l
    //                                               n o
    "  vec3 b = pixel(whole + vec2(0.0, -1.0)), c = pixel(whole + vec2(1.0, -1.0));\n"
    "  vec3 e = pixel(whole + vec2(-1.0, 0.0)), f = pixel(whole);\n"
    "  vec3 g = pixel(whole + vec2(1.0, 0.0)), h = pixel(whole + vec2(2.0, 0.0));\n"
    "  vec3 i = pixel(whole + vec2(-1.0, 1.0)), j = pixel(whole + vec2(0.0, 1.0));\n"
    "  vec3 k = pixel(whole + vec2(1.0, 1.0)), l = pixel(whole + vec2(2.0, 1.0));\n"
    "  vec3 n = pixel(whole + vec2(0.0, 2.0)), o = pixel(whole + vec2(1.0, 2.0));\n"
    "  float fl = light(f), gl = light(g), jl = light(j), kl = light(k);\n"
    "  vec2 way = vec2(0.0);\n"
    "  float strength = 0.0;\n"
    "  edge(way, strength, (1.0 - p.x) * (1.0 - p.y), light(b), light(e), fl, gl, jl);\n"
    "  edge(way, strength, p.x * (1.0 - p.y), light(c), fl, gl, light(h), kl);\n"
    "  edge(way, strength, (1.0 - p.x) * p.y, fl, light(i), jl, kl, light(n));\n"
    "  edge(way, strength, p.x * p.y, gl, jl, kl, light(l), light(o));\n"
    "  float size = dot(way, way);\n"
    // No edge at all: any direction does.
    "  way = size < 1.0 / 32768.0 ? vec2(1.0, 0.0) : way * inversesqrt(size);\n"
    "  strength *= 0.5;\n"
    "  strength *= strength;\n"
    // Longer on the diagonals, where the pixels are further apart.
    "  float diagonal = 1.0 / max(abs(way.x), abs(way.y));\n"
    "  vec2 stretch = vec2(1.0 + (diagonal - 1.0) * strength, 1.0 - 0.5 * strength);\n"
    "  float lobe = 0.5 - 0.29 * strength, end = 1.0 / lobe;\n"
    "  vec4 sum = vec4(0.0);\n"
    "  tap(sum, vec2(0.0, -1.0) - p, way, stretch, lobe, end, b);\n"
    "  tap(sum, vec2(1.0, -1.0) - p, way, stretch, lobe, end, c);\n"
    "  tap(sum, vec2(-1.0, 0.0) - p, way, stretch, lobe, end, e);\n"
    "  tap(sum, -p, way, stretch, lobe, end, f);\n"
    "  tap(sum, vec2(1.0, 0.0) - p, way, stretch, lobe, end, g);\n"
    "  tap(sum, vec2(2.0, 0.0) - p, way, stretch, lobe, end, h);\n"
    "  tap(sum, vec2(-1.0, 1.0) - p, way, stretch, lobe, end, i);\n"
    "  tap(sum, vec2(0.0, 1.0) - p, way, stretch, lobe, end, j);\n"
    "  tap(sum, vec2(1.0, 1.0) - p, way, stretch, lobe, end, k);\n"
    "  tap(sum, vec2(2.0, 1.0) - p, way, stretch, lobe, end, l);\n"
    "  tap(sum, vec2(0.0, 2.0) - p, way, stretch, lobe, end, n);\n"
    "  tap(sum, vec2(1.0, 2.0) - p, way, stretch, lobe, end, o);\n"
    // The window's lower lobe would leave a bright or dark rim: nothing beyond the four pixels around the place.
    "  vec3 low = min(min(f, g), min(j, k)), high = max(max(f, g), max(j, k));\n"
    "  put(vec4(clamp(sum.rgb / sum.a, low, high), READ(u_source, v_at).a));\n"
    "}\n";

// ---- FSR 1: RCAS

// Takes from each pixel a part of its four neighbours, as much as the setting says and no more than keeps every colour
// within its range.
constexpr const char* kRcas =
    "uniform float u_sharp;\n"
    "void main() {\n"
    "  vec2 at = v_at * u_size.xy;\n"
    "  vec4 m = FETCH(u_source, at);\n"
    "  vec3 a = FETCH(u_source, at + vec2(0.0, 1.0)).rgb, b = FETCH(u_source, at - vec2(0.0, 1.0)).rgb;\n"
    "  vec3 c = FETCH(u_source, at + vec2(1.0, 0.0)).rgb, d = FETCH(u_source, at - vec2(1.0, 0.0)).rgb;\n"
    "  vec3 low = min(min(a, b), min(c, d)), high = max(max(a, b), max(c, d));\n"
    // The share that takes a colour to 0, and the one that takes it to 1. Neither divides by nothing.
    "  vec3 to_dark = min(low, m.rgb) / max(4.0 * high, 1.0 / 1024.0);\n"
    "  vec3 to_light = (1.0 - max(high, m.rgb)) / min(4.0 * low - 4.0, -1.0 / 1024.0);\n"
    "  vec3 most = max(-to_dark, to_light);\n"
    "  float share = max(-0.1875, min(max(most.r, max(most.g, most.b)), 0.0)) * u_sharp;\n"
    "  put(vec4((share * (a + b + c + d) + m.rgb) / (4.0 * share + 1.0), m.a));\n"
    "}\n";

// ---- FXAA 3.11

// Where the brightness jumps from a pixel to the next, looks along the edge for its two ends and mixes in the pixel over
// the edge, as much as a straight line between the ends would cover.
constexpr const char* kFxaa =
    "float light(vec3 c) { return dot(c, vec3(0.299, 0.587, 0.114)); }\n"
    "float near(float x, float y) { return light(FETCH(u_source, v_at * u_size.xy + vec2(x, y)).rgb); }\n"
    "float along(vec2 at) { return light(READ(u_source, at).rgb); }\n"
    "void main() {\n"
    "  vec2 px = u_size.zw;\n"
    "  vec4 own = FETCH(u_source, v_at * u_size.xy);\n"
    "  float m = light(own.rgb), n = near(0.0, 1.0), s = near(0.0, -1.0), e = near(1.0, 0.0), w = near(-1.0, 0.0);\n"
    "  float high = max(m, max(max(n, s), max(e, w))), range = high - min(m, min(min(n, s), min(e, w)));\n"
    // No edge worth it, as in most of a frame.
    "  if (range < max(0.0625, high * 0.125)) {\n"
    "    put(own);\n"
    "    return;\n"
    "  }\n"
    "  float ne = near(1.0, 1.0), sw = near(-1.0, -1.0), nw = near(-1.0, 1.0), se = near(1.0, -1.0);\n"
    // Along the rows, or along the columns?
    "  bool level = abs(nw + sw - 2.0 * w) + 2.0 * abs(n + s - 2.0 * m) + abs(ne + se - 2.0 * e) >=\n"
    "               abs(nw + ne - 2.0 * n) + 2.0 * abs(w + e - 2.0 * m) + abs(sw + se - 2.0 * s);\n"
    // How far the pixel stands out from all those around it: for single dots and thin lines.
    "  float alone = clamp(abs((2.0 * (n + s + e + w) + ne + nw + se + sw) / 12.0 - m) / range, 0.0, 1.0);\n"
    "  alone = (3.0 - 2.0 * alone) * alone * alone;\n"
    "  alone = 0.75 * alone * alone;\n"
    // The edge is towards the side with the larger jump.
    "  vec2 over = level ? vec2(0.0, px.y) : vec2(px.x, 0.0), way = level ? vec2(px.x, 0.0) : vec2(0.0, px.y);\n"
    "  float other = level ? n : e, back = level ? s : w;\n"
    "  float jump = max(abs(other - m), abs(back - m));\n"
    "  if (abs(back - m) > abs(other - m)) {\n"
    "    over = -over;\n"
    "    other = back;\n"
    "  }\n"
    "  float mean = 0.5 * (m + other), enough = 0.25 * jump;\n"
    // Both ways along the line between the two pixels, until its brightness is another: there the edge ends.
    "  vec2 a = v_at + 0.5 * over - way, b = v_at + 0.5 * over + way;\n"
    "  float at_a = along(a) - mean, at_b = along(b) - mean;\n"
    "  for (int i = 0; i < 4; ++i) {\n"
    "    bool more_a = abs(at_a) < enough, more_b = abs(at_b) < enough;\n"
    "    if (!more_a && !more_b) break;\n"
    "    float by = i == 0 ? 1.5 : i == 1 ? 2.0 : i == 2 ? 4.0 : 12.0;\n"
    "    if (more_a) a -= way * by;\n"
    "    if (more_b) b += way * by;\n"
    // After the last step the end is taken to be there.
    "    if (more_a && i < 3) at_a = along(a) - mean;\n"
    "    if (more_b && i < 3) at_b = along(b) - mean;\n"
    "  }\n"
    "  float to_a = level ? v_at.x - a.x : v_at.y - a.y, to_b = level ? b.x - v_at.x : b.y - v_at.y;\n"
    // Only the half of the edge that the line takes from this pixel's side.
    "  bool ours = ((to_a < to_b ? at_a : at_b) < 0.0) != (m < mean);\n"
    "  float share = ours ? 0.5 - min(to_a, to_b) / (to_a + to_b) : 0.0;\n"
    "  put(vec4(READ(u_source, v_at + over * max(share, alone)).rgb, own.a));\n"
    "}\n";

// ---- SMAA 1x: three passes, with the values of its medium preset

// Which pixels have an edge at their left (red) and at their upper side (green), "up" being towards the first row.
constexpr const char* kSmaaEdges =
    "float light(vec2 by) { return dot(FETCH(u_source, v_at * u_size.xy + by).rgb, vec3(0.2126, 0.7152, 0.0722)); }\n"
    "void main() {\n"
    "  float m = light(vec2(0.0)), l = light(vec2(-1.0, 0.0)), u = light(vec2(0.0, -1.0));\n"
    "  vec2 jump = abs(m - vec2(l, u)), edges = step(0.1, jump);\n"
    "  if (edges.x + edges.y > 0.0) {\n"
    // Not one beside a jump twice as large: the eye follows that one.
    "    vec2 beyond = abs(m - vec2(light(vec2(1.0, 0.0)), light(vec2(0.0, 1.0))));\n"
    "    vec2 before = abs(vec2(l, u) - vec2(light(vec2(-2.0, 0.0)), light(vec2(0.0, -2.0))));\n"
    "    vec2 most = max(jump, max(beyond, before));\n"
    "    edges *= step(max(most.x, most.y), 2.0 * jump);\n"
    "  }\n"
    "  o_colour = vec4(edges, 0.0, 0.0);\n"
    "}\n";

// For each edge of a pixel, how much of the pixel and of the one over the edge the smoothed line takes: red and green
// for the upper one, blue and alpha for the left one. From the distances to the line's two ends and from what crosses it
// there, by the table of smaa_area.h.
constexpr const char* kSmaaWeights =
    "uniform sampler2D u_second;\n"
    // Whether an edge crosses the line in a pixel.
    "float across(vec2 at, bool level) {\n"
    "  vec2 e = FETCH(u_source, at).rg;\n"
    "  return level ? e.r : e.g;\n"
    "}\n"
    // Follows the edge from `at` by two pixels a step, until it ends, another one crosses it, or eight steps are done.
    // Where that is, in pixels along the line. `first` is for the way to the line's left or upper end. One linear read
    // takes in both pixels of a step and what crosses the line in either: 0.875 of the line alone is all of it.
    "float end(vec2 at, vec2 by, bool level, bool first) {\n"
    "  vec2 e = vec2(0.0, 1.0);\n"  // what crosses, and the edge itself
    "  for (int i = 0; i < 8 && e.y > 0.8281 && e.x == 0.0; ++i) {\n"
    "    e = READ(u_source, at).rg;\n"
    "    if (!level) e = e.yx;\n"
    "    at += by * u_size.zw;\n"
    "  }\n"
    // Of the last step's two pixels, how many still belong to the line. They are read one by one: a GPU that places a
    // linear read roughly would mix them wrongly. `x` is what crosses in the nearer one, on the line's own side and over
    // the edge, and then the same in the farther one; `l` is the line itself in both.
    "  vec2 place = at * u_size.xy, near = place - by, over = level ? vec2(0.0, -1.0) : vec2(-1.0, 0.0);\n"
    "  vec2 next = near + by * 0.5;\n"
    "  vec2 own = FETCH(u_source, near).rg, far = FETCH(u_source, next).rg;\n"
    "  vec4 x = vec4(level ? own.r : own.g, across(near + over, level), level ? far.r : far.g, across(next + over, level));\n"
    "  vec2 l = level ? vec2(own.g, far.g) : vec2(own.r, far.r);\n"
    "  x = 1.0 - x;\n"
    "  float more = first ? l.x * (1.0 + l.y * x.y * x.x) : l.x * x.y * x.x * (1.0 + l.y * x.w * x.z);\n"
    "  return (level ? place.x : place.y) + (first ? 3.25 - more : more - 3.25);\n"
    "}\n"
    "vec2 area(vec2 far, float a, float b) {\n"
    "  vec2 at = 16.0 * floor(4.0 * vec2(a, b) + 0.5) + sqrt(far);\n"
    "  return READ(u_second, (at + 0.5) / 80.0).rg;\n"
    "}\n"
    "void main() {\n"
    "  vec2 px = u_size.zw, here = v_at * u_size.xy;\n"
    "  vec2 edges = FETCH(u_source, here).rg;\n"
    "  vec4 weights = vec4(0.0);\n"
    "  if (edges.g > 0.0) {\n"
    "    float a = end(v_at + vec2(-0.25, -0.125) * px, vec2(-2.0, 0.0), true, true);\n"
    "    float b = end(v_at + vec2(1.25, -0.125) * px, vec2(2.0, 0.0), true, false);\n"
    "    float y = v_at.y - 0.25 * px.y;\n"
    "    weights.rg = area(abs(floor(vec2(a, b) - here.x + 0.5)), READ(u_source, vec2(a * px.x, y)).r,\n"
    "                      READ(u_source, vec2((b + 1.0) * px.x, y)).r);\n"
    "  }\n"
    "  if (edges.r > 0.0) {\n"
    "    float a = end(v_at + vec2(-0.125, -0.25) * px, vec2(0.0, -2.0), false, true);\n"
    "    float b = end(v_at + vec2(-0.125, 1.25) * px, vec2(0.0, 2.0), false, false);\n"
    "    float x = v_at.x - 0.25 * px.x;\n"
    "    weights.ba = area(abs(floor(vec2(a, b) - here.y + 0.5)), READ(u_source, vec2(x, a * px.y)).g,\n"
    "                      READ(u_source, vec2(x, (b + 1.0) * px.y)).g);\n"
    "  }\n"
    "  o_colour = weights;\n"
    "}\n";

// Mixes each pixel with those over its edges by the weights, its own and those of the pixels after it.
constexpr const char* kSmaaBlend =
    "uniform sampler2D u_second;\n"
    "void main() {\n"
    "  vec2 here = v_at * u_size.xy;\n"
    "  vec4 own = FETCH(u_second, here);\n"
    // To the right, down, to the left and up.
    "  vec4 w = vec4(FETCH(u_second, here + vec2(1.0, 0.0)).a, FETCH(u_second, here + vec2(0.0, 1.0)).g, own.z, own.x);\n"
    "  if (dot(w, vec4(1.0)) < 1e-5) {\n"
    "    put(FETCH(u_source, here));\n"
    "    return;\n"
    "  }\n"
    "  bool level = max(w.x, w.z) > max(w.y, w.w);\n"
    "  vec4 by = level ? vec4(w.x, 0.0, w.z, 0.0) : vec4(0.0, w.y, 0.0, w.w);\n"
    "  vec2 share = level ? w.xz : w.yw;\n"
    "  share /= share.x + share.y;\n"
    // A linear read between two pixels mixes them.
    "  vec4 at = by * vec4(u_size.zw, -u_size.zw) + v_at.xyxy;\n"
    "  put(share.x * READ(u_source, at.xy) + share.y * READ(u_source, at.zw));\n"
    "}\n";

// ---- Image Scaling: its brightness, its map of edges, and the scaling itself

constexpr const char* kNisLight = "void main() { o_colour = vec4(dot(FETCH(u_source, v_at * u_size.xy).rgb, vec3(0.2126, 0.7152, 0.0722))); }\n";

// How much each pixel lies on an edge along the rows, along the columns and along either diagonal.
constexpr const char* kNisEdges =
    "float p(float x, float y) { return FETCH(u_source, v_at * u_size.xy + vec2(x, y)).r; }\n"
    "void main() {\n"
    "  float a = p(-1.0, -1.0), b = p(0.0, -1.0), c = p(1.0, -1.0), d = p(-1.0, 0.0), f = p(1.0, 0.0);\n"
    "  float g = p(-1.0, 1.0), h = p(0.0, 1.0), i = p(1.0, 1.0);\n"
    "  float rows = abs(a + b + c - g - h - i), columns = abs(a + d + g - c - f - i);\n"
    "  float falling = abs(d + a + b - h - i - f), rising = abs(d + g + h - b - c - f);\n"
    "  float straight = max(rows, columns), least = min(rows, columns);\n"
    "  float slanted = max(falling, rising), least_slanted = min(falling, rising);\n"
    "  o_colour = vec4(0.0);\n"
    "  if (straight + slanted == 0.0) return;\n"
    // Clearly one way and not the other, and more than noise.
    "  const float kRatio = 2.0 * 1127.0 / 1024.0, kLeast = 64.0 / 1024.0;\n"
    "  bool is_straight = straight > least * kRatio && straight > kLeast && straight > least_slanted;\n"
    "  bool is_slanted = slanted > least_slanted * kRatio && slanted > kLeast && slanted > least;\n"
    "  float share = min(straight / (straight + slanted), 1.0);\n"
    "  float s = is_straight ? (is_slanted ? share : 1.0) : 0.0, t = is_slanted ? (is_straight ? 1.0 - share : 1.0) : 0.0;\n"
    "  o_colour = vec4(straight == rows ? s : 0.0, straight == rows ? 0.0 : s, slanted == falling ? t : 0.0,\n"
    "                  slanted == falling ? 0.0 : t);\n"
    "}\n";

// The brightness of 6 x 6 source pixels around the place: filtered along whatever edges the map has there, and the rest
// plainly. The colour comes from a linear read, moved to that brightness.
constexpr const char* kNis =
    "uniform sampler2D u_second, u_third, u_fourth;\n"  // the brightness, the map of edges, the filters' coefficients
    "uniform vec4 u_sharp;\n"  // the sharpening's least strength and what it grows by in dark parts, and its limit's
    "float p[36];\n"
    // The six coefficients of one filter for a place between two pixels, in 64 steps: 0 to resize with, 2 to sharpen.
    "void coefficients(int phase, int which, out vec4 a, out vec2 b) {\n"
    "  a = texelFetch(u_fourth, ivec2(which, phase), 0);\n"
    "  b = texelFetch(u_fourth, ivec2(which + 1, phase), 0).xy;\n"
    "}\n"
    // Six in a line, resized and sharpened.
    "float along(int phase, vec4 first, vec2 last) {\n"
    "  vec4 a;\n"
    "  vec2 b;\n"
    "  coefficients(phase, 0, a, b);\n"
    "  float y = dot(a, first) + dot(b, last);\n"
    "  coefficients(phase, 2, a, b);\n"
    "  float more = dot(a, first) + dot(b, last);\n"
    // Less in the bright parts.
    "  float dark = 1.0 - clamp((y - 0.45) / 0.45, 0.0, 1.0);\n"
    "  float limit = (dark * u_sharp.w + u_sharp.z) * y;\n"
    "  more = clamp(more * (dark * u_sharp.y + u_sharp.x), -limit, limit);\n"
    // And less where one side has much more contrast than the other, which would ring.
    "  float s = phase <= 32 ? first.x : first.w, t = phase <= 32 ? first.z : last.y;\n"
    "  float before = max(max(first.y, first.z), s) - min(min(first.y, first.z), s);\n"
    "  float after = max(max(first.w, last.x), t) - min(min(first.w, last.x), t);\n"
    "  float ratio = max(before, after) / (min(before, after) + 1.0 / 255.0);\n"
    "  return y + more * (1.0 - clamp((ratio - 2.0) / 8.0, 0.0, 1.0));\n"
    "}\n"
    // Across a diagonal: of seven places on the line through this one, half a pixel apart, the six around it. Four of them
    // are in `s` and those between in `t`; `at` is how far along the line this one is.
    "float slanted(vec4 s, vec3 t, float at) {\n"
    "  return at >= 1.0 ? along(int((at - 1.0) * 64.0), vec4(t.x, s.y, t.y, s.z), vec2(t.z, s.w))\n"
    "                   : along(int(at * 64.0), vec4(s.x, t.x, s.y, t.y), vec2(s.z, t.z));\n"
    "}\n"
    "void main() {\n"
    "  vec2 at = v_at * u_size.xy - 0.5, whole = floor(at), f = at - whole;\n"
    "  ivec2 steps = ivec2(f * 64.0), start = ivec2(whole) - 2;\n"
    "  for (int i = 0; i < 36; ++i) p[i] = FETCH(u_second, start + ivec2(i % 6, i / 6)).r;\n"
    "  vec4 ax, ay;\n"
    "  vec2 bx, by;\n"
    "  coefficients(steps.x, 0, ax, bx);\n"
    "  coefficients(steps.y, 0, ay, by);\n"
    // The plain filter: down each of the six columns, then across.
    "  vec4 c = ay.x * vec4(p[0], p[1], p[2], p[3]) + ay.y * vec4(p[6], p[7], p[8], p[9]) +\n"
    "           ay.z * vec4(p[12], p[13], p[14], p[15]) + ay.w * vec4(p[18], p[19], p[20], p[21]) +\n"
    "           by.x * vec4(p[24], p[25], p[26], p[27]) + by.y * vec4(p[30], p[31], p[32], p[33]);\n"
    "  vec2 d = ay.x * vec2(p[4], p[5]) + ay.y * vec2(p[10], p[11]) + ay.z * vec2(p[16], p[17]) +\n"
    "           ay.w * vec2(p[22], p[23]) + by.x * vec2(p[28], p[29]) + by.y * vec2(p[34], p[35]);\n"
    "  float y = dot(ax, c) + dot(bx, d);\n"
    "  vec4 w = READ(u_third, v_at);\n"
    "  y *= 1.0 - w.x - w.y - w.z - w.w;\n"
    // Across an edge along the rows, one along the columns, and one along either diagonal.
    "  if (w.x > 0.0) {\n"
    "    y += w.x * along(steps.y, mix(vec4(p[2], p[8], p[14], p[20]), vec4(p[3], p[9], p[15], p[21]), f.x),\n"
    "                     mix(vec2(p[26], p[32]), vec2(p[27], p[33]), f.x));\n"
    "  }\n"
    "  if (w.y > 0.0) {\n"
    "    y += w.y * along(steps.x, mix(vec4(p[12], p[13], p[14], p[15]), vec4(p[18], p[19], p[20], p[21]), f.y),\n"
    "                     mix(vec2(p[16], p[17]), vec2(p[22], p[23]), f.y));\n"
    "  }\n"
    "  if (w.z > 0.0) {\n"
    "    float b = 0.5 * (f.x - f.y);\n"
    "    vec4 side = b >= 0.0 ? vec4(p[2], p[9], p[16], p[23]) : vec4(p[12], p[19], p[26], p[33]);\n"
    "    y += w.z * slanted(mix(vec4(p[7], p[14], p[21], p[28]), side, abs(b)),\n"
    "                       mix(vec3(p[13], p[20], p[27]), vec3(p[8], p[15], p[22]), b + 0.5), f.x + f.y);\n"
    "  }\n"
    "  if (w.w > 0.0) {\n"
    "    float b = 0.5 * (f.x + f.y) - 0.5;\n"
    "    vec4 side = b >= 0.0 ? vec4(p[32], p[27], p[22], p[17]) : vec4(p[18], p[13], p[8], p[3]);\n"
    "    y += w.w * slanted(mix(vec4(p[25], p[20], p[15], p[10]), side, abs(b)),\n"
    "                       mix(vec3(p[19], p[14], p[9]), vec3(p[26], p[21], p[16]), b + 0.5), 1.0 + f.x - f.y);\n"
    "  }\n"
    "  vec4 own = READ(u_source, v_at);\n"
    "  put(vec4(clamp(own.rgb + y - dot(own.rgb, vec3(0.2126, 0.7152, 0.0722)), 0.0, 1.0), own.a));\n"
    "}\n";

}  // namespace arm32
