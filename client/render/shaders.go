package render

// Shared GLSL #version 330 shaders for the directional shadow pass and lit/shadowed 3D units & props.
// Terrain shares the exact same lightVP + texture2 (shadowMap) + sunDir convention in terrain.go.

const shadowDepthVS = `#version 330

in vec3 vertexPosition;

uniform mat4 mvp;

void main() {
    gl_Position = mvp * vec4(vertexPosition, 1.0);
}
`

const shadowDepthFS = `#version 330

out vec4 finalColor;

void main() {
    finalColor = vec4(1.0);
}
`

const unitLitVS = `#version 330

in vec3 vertexPosition;
in vec3 vertexNormal;
in vec4 vertexColor;

uniform mat4 mvp;
uniform mat4 matModel;
uniform mat4 lightVP;

out vec3 fragWorldPos;
out vec3 fragNormal;
out vec4 fragColor;
out vec4 fragLightSpace;

void main() {
    vec4 wp = matModel * vec4(vertexPosition, 1.0);
    fragWorldPos = wp.xyz;
    fragNormal = normalize(mat3(matModel) * vertexNormal);
    fragColor = vertexColor;
    // Slight normal offset along world normal eliminates shadow acne on sloped armor faces
    fragLightSpace = lightVP * vec4(wp.xyz + fragNormal * 0.14, 1.0);
    gl_Position = mvp * vec4(vertexPosition, 1.0);
}
`

const unitLitFS = `#version 330

in vec3 fragWorldPos;
in vec3 fragNormal;
in vec4 fragColor;
in vec4 fragLightSpace;

uniform sampler2D texture2; // directional shadow depth map (bound via MapNormal)
uniform vec3 sunDir;
uniform vec3 teamColor;
uniform vec3 teamAccent;
uniform float shadowEnabled;
uniform float shadowTexelSize;

out vec4 finalColor;

float sampleShadowPCF(vec4 lightPos, float ndotl) {
    if (shadowEnabled < 0.5) return 1.0;
    vec3 proj = lightPos.xyz / max(lightPos.w, 0.0001);
    proj = proj * 0.5 + 0.5;
    if (proj.x <= 0.002 || proj.x >= 0.998 || proj.y <= 0.002 || proj.y >= 0.998 || proj.z > 1.0 || proj.z < 0.0) {
        return 1.0;
    }
    float bias = max(0.0012 * (1.0 - ndotl), 0.00045);
    float lit = 0.0;
    for (int y = -1; y <= 1; y++) {
        for (int x = -1; x <= 1; x++) {
            float d = texture(texture2, proj.xy + vec2(float(x), float(y)) * shadowTexelSize).r;
            lit += (proj.z - bias <= d) ? 1.0 : 0.0;
        }
    }
    return lit / 9.0;
}

void main() {
    // Decode vertexColor.a team-tint convention:
    //   a < 0.05  -> literal RGB (tracks, barrels, rocks, metallic parts)
    //   a < 0.78  -> primary team hull color modulated by vertexColor.r
    //   a >= 0.78 -> accent team turret/deck color modulated by vertexColor.r
    vec3 albedo;
    if (fragColor.a < 0.05) {
        albedo = fragColor.rgb;
    } else if (fragColor.a < 0.78) {
        albedo = teamColor * fragColor.r;
    } else {
        albedo = teamAccent * fragColor.r;
    }

    vec3 N = normalize(fragNormal);
    vec3 L = normalize(sunDir);
    float ndotl = clamp(dot(N, L), 0.0, 1.0);
    float shadow = sampleShadowPCF(fragLightSpace, ndotl);

    // Match terrain lighting warmth while keeping silhouettes crisp from 90° top-down
    vec3 ambient = vec3(0.46, 0.50, 0.56);
    // Subtle top-facing hemisphere boost so upper armor reads cleanly over dark tracks/cliffs
    float hemi = 0.06 * clamp(N.y, 0.0, 1.0);
    vec3 sunLight = vec3(0.76, 0.73, 0.66) * (0.14 + 0.86 * ndotl) * mix(0.36, 1.0, shadow);

    vec3 col = albedo * (ambient + hemi + sunLight);
    finalColor = vec4(clamp(col, 0.0, 1.0), 1.0);
}
`
