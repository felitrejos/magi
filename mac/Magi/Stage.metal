#include <metal_stdlib>
using namespace metal;

struct Scene {
    float4 eye, right, up, ahead;
    float2 size;
    float focal, scale, time, opacity, tinted, shadow;
    float4 bounds, shadowBounds, tint;
    int samples, glows;
};
struct Pose { float4 place, x, y, z; };
struct Board { float2 center; float half_, asleep, since, opacity; uint slice; };
struct Mark { float2 center, along; float half_, brightness; };

struct Flat { float4 position [[position]]; float2 point; };
struct BoardPoint { float4 position [[position]]; float2 point; uint index [[flat]]; };
struct DotPoint { float4 position [[position]]; float2 uv; float brightness [[flat]]; };

static float2 corner(uint id) { return float2(id & 1, id >> 1) * 2 - 1; }
static float4 clip(float2 point, float2 size) { return float4(point.x / size.x * 2 - 1, 1 - point.y / size.y * 2, 0, 1); }

static float hash(float2 p) { return fract(sin(dot(p, float2(127.1, 311.7))) * 43758.5453); }
static float noise(float2 p) {
    float2 cell = floor(p), f = fract(p);
    f = f * f * (3 - 2 * f);
    return mix(mix(hash(cell), hash(cell + float2(1, 0)), f.x), mix(hash(cell + float2(0, 1)), hash(cell + 1), f.x), f.y);
}
static float3 glowing(float v) {
    float3 color = mix(float3(0, 0.03, 0.30), float3(0, 0.36, 1), smoothstep(0, 0.35, v));
    color = mix(color, float3(0.10, 0.92, 1), smoothstep(0.3, 0.75, v));
    return mix(color, float3(0.92, 1, 1), smoothstep(0.8, 1.5, v)) * min(v * 1.5, 1.15);
}

vertex DotPoint dotVertex(uint id [[vertex_id]], uint index [[instance_id]], constant Mark *marks [[buffer(0)]], constant Scene &scene [[buffer(1)]]) {
    constant Mark &mark = marks[index];
    float2 uv = corner(id), side = float2(-mark.along.y, mark.along.x) / max(length(mark.along), 1e-4) * mark.half_;
    return { clip(mark.center + mark.along * uv.x + side * uv.y, scene.size), uv, mark.brightness };
}
fragment float4 dotFragment(DotPoint in [[stage_in]]) {
    float2 edge = fwidth(in.uv), cover = smoothstep(1 + edge * 0.2, 1 - edge * 1.2, abs(in.uv));
    return float4(glowing(in.brightness) * cover.x * cover.y, 1);
}

vertex Flat inkVertex(uint id [[vertex_id]], constant Scene &scene [[buffer(1)]]) {
    float2 point = (corner(id) * 0.5 + 0.5) * scene.size;
    return { clip(point, scene.size), point };
}
fragment float4 inkFragment(Flat in [[stage_in]], constant Scene &scene [[buffer(1)]], texture2d<float> sharp [[texture(0)]], texture2d<float> near [[texture(1)]], texture2d<float> wide [[texture(2)]]) {
    constexpr sampler s(filter::linear, address::clamp_to_edge);
    float2 uv = in.point / scene.size;
    float3 color = 1 - exp(-(sharp.sample(s, uv).rgb * 1.25 + (near.sample(s, uv).rgb * 0.85 + wide.sample(s, uv).rgb * 0.75) * 0.45));
    return float4(color, dot(color, float3(0.25, 0.35, 0.4)));
}

vertex BoardPoint boardVertex(uint id [[vertex_id]], uint index [[instance_id]], constant Board *boards [[buffer(0)]], constant Scene &scene [[buffer(1)]]) {
    float2 point = corner(id) * 1.7;
    return { clip(boards[index].center + point * boards[index].half_, scene.size), point, index };
}
fragment float4 boardFragment(BoardPoint in [[stage_in]], constant Board *boards [[buffer(0)]], constant Scene &scene [[buffer(1)]], texture2d_array<float> figures [[texture(0)]], texture2d_array<float> landings [[texture(1)]]) {
    constexpr sampler s(filter::linear, mip_filter::linear, address::clamp_to_zero);
    constexpr sampler exact(filter::nearest, address::clamp_to_zero);
    constant Board &board = boards[in.index];
    float cells = 42;
    float2 uv = in.point * 0.5 + 0.5, grid = uv * cells, id = floor(grid), within = fract(grid) - 0.5, center = (id + 0.5) / cells;
    float pitch = board.half_ * 2 / cells * scene.scale;
    float covered = figures.sample(exact, center, board.slice, level(0)).r;
    float age = scene.time - landings.sample(exact, center, board.slice).r;
    float flicker = mix(0.55, noise(id * 0.13 + float2(0, scene.time * 0.9)), saturate(pitch / 3 - 0.6));
    float awake = age > 0 ? 0.40 + 0.52 * flicker + 0.10 * hash(id * 3.1) + 1.1 * exp(-age * 7) : 0;
    float v = covered * (0.20 * board.asleep * (0.8 + 0.4 * hash(id)) + awake);
    float2 edge = abs(within) - float2(0.30, 0.22);
    float distance = length(max(edge, 0.0)) + min(max(edge.x, edge.y), 0.0) - 0.12, aa = 0.75 / max(pitch, 0.5);
    float dotted = mix(0.78, smoothstep(aa, -aa, distance), saturate((pitch - 1.4) / 1.6));
    float halo = figures.sample(s, uv, board.slice, level(1.8)).r * (board.since > 0 ? saturate(board.since * 6) : 0.12 * board.asleep);
    float3 color = glowing(v) * dotted + float3(0, 0.0924, 0.2604) * halo * saturate(pitch / 3);
    float alpha = saturate(max(dotted * saturate(v * 3), halo * 0.25 * saturate(pitch / 3))) * 0.85;
    return float4(color, alpha) * board.opacity;
}

constexpr sampler shaped(filter::linear, address::clamp_to_edge);
constant float unit = 0.000647;

static float2 outlines(float2 p, texture2d<float> shape) {
    float2 at = float2(584.7, 449.9) + float2(p.x, -p.y) / unit, within = clamp(at, 4.0, 1020.0);
    return (shape.sample(shaped, within / 1024).rg + length(at - within)) * unit;
}
static float solid(float3 p, texture2d<float> shape) {
    float2 outline = outlines(p.xy, shape);
    float thick = 0.034 * sqrt(saturate(1 - pow(1 - saturate(-outline.y / 0.066), 2.0))) + 0.004, rounding = 0.012;
    float2 q = float2(outline.x + rounding, abs(p.z) - thick + rounding);
    return min(max(q.x, q.y), 0.0) + length(max(q, 0.0)) - rounding;
}
static float3 room(float3 d) {
    float3 color = mix(float3(0.05, 0.055, 0.07), float3(0.34, 0.37, 0.43), smoothstep(-0.5, 1.0, d.z));
    float soft = 0.11;
    float window = smoothstep(0.42 + soft, 0.42 - soft, abs(d.x + 0.35)) * smoothstep(0.16 + soft, 0.16 - soft, abs(d.z - 0.72)) * step(d.y, 0.3);
    float strip = smoothstep(0.10 + soft, 0.10 - soft, abs(d.x - 0.78)) * smoothstep(0.5 + soft, 0.5 - soft, abs(d.z - 0.1));
    return color + window * float3(6.5, 6.4, 6.2) + strip * float3(5.0, 5.4, 6.2);
}
static float3 paint(float2 p) {
    float line = p.x + 0.047 + 0.14 * (p.y - 0.085);
    float along = dot(p, normalize(float2(0.292, 0.076))), across = dot(p, normalize(float2(-0.076, 0.292)));
    float bend = across + 0.012 * sin(along * 13);
    float grain = noise(float2(along * 9, bend * 210)) * 0.6 + noise(float2(along * 22, bend * 520)) * 0.4;
    float ring = 0.5 + 0.5 * sin(bend * 420 + 3 * noise(float2(along * 7, bend * 30)));
    float3 wood = mix(float3(0.66, 0.44, 0.27), float3(0.90, 0.72, 0.52), 0.35 + 0.45 * grain + 0.2 * ring);
    float3 color = mix(wood, float3(0.88, 0.87, 0.84), smoothstep(-0.0012, 0.0012, line));
    return mix(color, float3(1.0, 0.30, 0.10), smoothstep(-0.0012, 0.0012, line - 0.0195));
}
static float4 boomerang(float3 ray, constant Pose &pose, constant Scene &scene, constant float4 *glows, texture2d<float> shape) {
    float3 center = pose.place.xyz, from = scene.eye.xyz - center;
    float along = dot(from, ray), inside = along * along - dot(from, from) + 0.1225;
    if (inside < 0) return 0;
    float3x3 toBody = transpose(float3x3(pose.x.xyz, pose.y.xyz, pose.z.xyz));
    float3 origin = toBody * from, way = toBody * ray;
    float t = max(0.0, -along - sqrt(inside)), end = -along + sqrt(inside), d = 1;
    if (abs(origin.z) > 0.040) t = max(t, (abs(origin.z) - 0.040) / max(abs(way.z), 1e-4));
    for (int i = 0; i < 64 && t < end; i++) {
        d = solid(origin + way * t, shape);
        if (d < 0.0006) break;
        t += d * 0.6;
    }
    if (d > 0.0016) return 0;
    float3 p = origin + way * t;
    float2 e = float2(0.0022, 0);
    float3 n = normalize(float3(solid(p + e.xyy, shape) - solid(p - e.xyy, shape), solid(p + e.yxy, shape) - solid(p - e.yxy, shape), solid(p + e.yyx, shape) - solid(p - e.yyx, shape)));
    float3 normal = pose.x.xyz * n.x + pose.y.xyz * n.y + pose.z.xyz * n.z, base = paint(p.xy);
    float light = saturate(dot(normal, normalize(float3(-0.45, -0.75, 0.85))) * 0.80 + 0.20);
    float3 color = base * (light * float3(0.88, 0.86, 0.82) + (0.27 + 0.10 * normal.z) * float3(0.80, 0.88, 1.0));
    float3 at = center + pose.x.xyz * p.x + pose.y.xyz * p.y + pose.z.xyz * p.z;
    for (int i = 0; i < scene.glows; i++) {
        float3 to = glows[i].xyz - at;
        float far = length(to), glow = glows[i].w * saturate(dot(normal, to / far) * 0.6 + 0.4) / (0.6 + far * far * 0.35);
        color += (base * 0.8 + 0.12) * float3(0.10, 0.75, 1.0) * glow * 1.5;
    }
    color += room(reflect(ray, normal)) * (0.05 + 0.95 * pow(1 - saturate(dot(normal, -ray)), 5.0));
    return float4(color, 1);
}

static Flat within(uint id, float4 bounds, float2 size) {
    float2 point = mix(bounds.xy, bounds.zw, corner(id) * 0.5 + 0.5);
    return { clip(point, size), point };
}
vertex Flat boomerangVertex(uint id [[vertex_id]], constant Scene &scene [[buffer(1)]]) { return within(id, scene.bounds, scene.size); }
fragment float4 boomerangFragment(Flat in [[stage_in]], constant Pose *poses [[buffer(0)]], constant Scene &scene [[buffer(1)]], constant float4 *glows [[buffer(2)]], texture2d<float> shape [[texture(0)]]) {
    float4 sum = 0;
    for (int i = 0; i < scene.samples; i++) {
        float2 jitter = (fract(float2(0.7548777, 0.5698403) * (i + 1)) - 0.5) / scene.scale, n = (in.point + jitter - scene.size / 2) / scene.focal;
        sum += boomerang(normalize(scene.ahead.xyz + scene.right.xyz * n.x - scene.up.xyz * n.y), poses[i], scene, glows, shape);
    }
    sum /= scene.samples;
    sum.rgb = sum.rgb / (1 + max(0.0, max(sum.r, max(sum.g, sum.b)) - sum.a) * 0.6);
    sum.rgb = min(mix(sum.rgb, scene.tint.rgb * sum.a, scene.tinted), sum.a);
    return sum * scene.opacity;
}

vertex Flat shadowVertex(uint id [[vertex_id]], constant Scene &scene [[buffer(1)]]) { return within(id, scene.shadowBounds, scene.size); }
fragment float4 shadowFragment(Flat in [[stage_in]], constant Scene &scene [[buffer(1)]], texture2d<float> shape [[texture(0)]]) {
    float2 middle = (scene.shadowBounds.xy + scene.shadowBounds.zw) / 2, reach = (scene.shadowBounds.zw - scene.shadowBounds.xy) / 2;
    float2 p = (in.point - middle) / reach * 0.42;
    float edge = smoothstep(1.0, 0.8, length(in.point - middle) / reach.x);
    return float4(0, 0, 0, scene.shadow * edge * smoothstep(0.075, -0.06, outlines(float2(p.x, -p.y), shape).x));
}
