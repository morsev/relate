(() => {
  "use strict";

  const reducedMotion = window.matchMedia && window.matchMedia("(prefers-reduced-motion: reduce)").matches;
  const startMs = performance.now();

  let magneticEnabled = !reducedMotion;
  let pointer = { x: -9999, y: -9999 };
  let botTypes = ["clover", "flower", "star", "ghost", "mech", "circle", "hexagon", "square"];
  let botIdx = 0;
  let botShading = "fabric";
  let botWorking = false;

  let orbStates = ["connecting", "searching", "solving", "working", "weaving", "composing", "breathing", "shaping", "listening"];
  let heroOrbIdx = 0;

  // Voice state (VoiceGlow + VoiceRing + VoicePosition)
  let voiceOpen = false;
  let voiceState = "idle"; // idle | listening | processing | speaking
  let voiceRingType = "ring"; // ring | mono
  let voiceEmotion = "calm"; // calm | positive | negative
  let voiceDemoDrive = true;
  let voicePanInput = 0.0;
  let voiceDistInput = 0.25;
  let micStream = null;
  let audioCtx = null;
  let analyser = null;
  let freqData = null;

  // Distortion wave state
  let waveStart = -1;
  let waveOrigin = { x: 0.5, y: 0.9 };
  let waveType = "vertical"; // vertical | horizontal | center
  let waveDuration = 0.68;

  // Gooey menu state
  let gooeyOpen = false;
  const gooeyTargets = [
    { id: "goo-fit", dx: -68, dy: -6 },
    { id: "goo-virt", dx: -52, dy: -54 },
    { id: "goo-health", dx: -6, dy: -72 },
    { id: "goo-voice", dx: -108, dy: -46 },
  ];
  const gooeyCur = gooeyTargets.map(() => ({ x: 0, y: 0 }));

  // WebGL2 Liquid Metal renderer
  let metalGL = null;
  let metalProg = null;
  let metalCanvas = null;

  function initMetalWebGL(canvas) {
    if (!canvas) return;
    metalCanvas = canvas;
    const gl = canvas.getContext("webgl2", { alpha: true, antialias: true });
    if (!gl) return;
    const vs = `#version 300 es
      in vec2 p; out vec2 uv;
      void main(){ uv = p*0.5+0.5; gl_Position = vec4(p,0,1); }`;
    const fs = `#version 300 es
      precision highp float;
      in vec2 uv; out vec4 frag;
      uniform float uTime;
      uniform vec2 uPtr;
      void main(){
        vec2 c = uv - 0.5;
        float dent = exp(-length(uv - uPtr) * 4.5) * 0.22;
        float w1 = sin(uv.x*7.0 + uTime*1.8 + dent*12.0) * 0.5 + 0.5;
        float w2 = cos(uv.y*9.0 - uTime*1.3 + uv.x*4.0) * 0.5 + 0.5;
        float sheen = pow(clamp(w1*0.6 + w2*0.4 + dent, 0.0, 1.0), 1.6);
        vec3 base = vec3(0.32, 0.36, 0.42);
        vec3 chrome = vec3(0.92, 0.94, 0.98);
        vec3 warm = vec3(0.83, 0.60, 0.42);
        vec3 cool = vec3(0.42, 0.60, 0.77);
        vec3 col = mix(base, chrome, sheen);
        col = mix(col, warm, smoothstep(0.65, 0.95, w1) * 0.45);
        col = mix(col, cool, smoothstep(0.65, 0.95, w2) * 0.45);
        frag = vec4(col, 0.95);
      }`;
    const compile = (type, src) => {
      const s = gl.createShader(type);
      gl.shaderSource(s, src);
      gl.compileShader(s);
      return s;
    };
    const prog = gl.createProgram();
    gl.attachShader(prog, compile(gl.VERTEX_SHADER, vs));
    gl.attachShader(prog, compile(gl.FRAGMENT_SHADER, fs));
    gl.linkProgram(prog);
    const buf = gl.createBuffer();
    gl.bindBuffer(gl.ARRAY_BUFFER, buf);
    gl.bufferData(gl.ARRAY_BUFFER, new Float32Array([-1, -1, 1, -1, -1, 1, 1, 1]), gl.STATIC_DRAW);
    const loc = gl.getAttribLocation(prog, "p");
    gl.enableVertexAttribArray(loc);
    gl.vertexAttribPointer(loc, 2, gl.FLOAT, false, 0, 0);
    metalGL = gl;
    metalProg = prog;
  }

  function renderMetalCTA(t) {
    if (!metalGL || !metalProg || !metalCanvas || metalCanvas.offsetParent === null) return;
    const rect = metalCanvas.getBoundingClientRect();
    const w = Math.max(40, Math.round(rect.width * (window.devicePixelRatio || 1)));
    const h = Math.max(20, Math.round(rect.height * (window.devicePixelRatio || 1)));
    if (metalCanvas.width !== w || metalCanvas.height !== h) {
      metalCanvas.width = w;
      metalCanvas.height = h;
    }
    const gl = metalGL;
    gl.viewport(0, 0, w, h);
    gl.useProgram(metalProg);
    gl.uniform1f(gl.getUniformLocation(metalProg, "uTime"), t);
    const ux = (pointer.x - rect.left) / Math.max(1, rect.width);
    const uy = 1 - (pointer.y - rect.top) / Math.max(1, rect.height);
    gl.uniform2f(gl.getUniformLocation(metalProg, "uPtr"), ux, uy);
    gl.drawArrays(gl.TRIANGLE_STRIP, 0, 4);
  }

  function renderMetalHeroText(t) {
    const c = document.getElementById("metal-hero-text");
    if (!c || c.offsetParent === null) return;
    const dpr = window.devicePixelRatio || 1;
    const w = 180, h = 38;
    if (c.width !== w * dpr) { c.width = w * dpr; c.height = h * dpr; }
    const ctx = c.getContext("2d");
    ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
    ctx.clearRect(0, 0, w, h);
    const shift = Math.sin(t * 1.3) * 60;
    const grad = ctx.createLinearGradient(shift, 0, w + shift, h);
    grad.addColorStop(0, "#8A94A6");
    grad.addColorStop(0.32, "#FFFFFF");
    grad.addColorStop(0.52, "#D49A6A");
    grad.addColorStop(0.75, "#6B9AC4");
    grad.addColorStop(1, "#F0F4F8");
    ctx.font = "600 26px 'JetBrains Mono', monospace";
    ctx.textAlign = "center";
    ctx.textBaseline = "middle";
    ctx.fillStyle = grad;
    ctx.fillText("Relate", w / 2, h / 2 + 1);
  }

  function renderThinkingOrb(canvas, state, size, t) {
    if (!canvas || !window.RelateMotion || canvas.offsetParent === null) return;
    const dpr = window.devicePixelRatio || 1;
    if (canvas.width !== size * dpr) { canvas.width = size * dpr; canvas.height = size * dpr; }
    const ctx = canvas.getContext("2d");
    ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
    ctx.clearRect(0, 0, size, size);
    const dots = JSON.parse(window.RelateMotion.thinkingOrb(state, size, t) || "[]");
    for (const d of dots) {
      ctx.fillStyle = `rgba(226, 226, 226, ${d.a.toFixed(3)})`;
      ctx.beginPath();
      ctx.arc(d.x, d.y, d.r, 0, Math.PI * 2);
      ctx.fill();
    }
  }

  function renderBotAvatar(canvas, t) {
    if (!canvas || !window.RelateMotion || canvas.offsetParent === null) return;
    const size = 38;
    const dpr = window.devicePixelRatio || 1;
    if (canvas.width !== size * dpr) { canvas.width = size * dpr; canvas.height = size * dpr; }
    const ctx = canvas.getContext("2d");
    ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
    ctx.clearRect(0, 0, size, size);

    const bt = botTypes[botIdx];
    const pose = JSON.parse(window.RelateMotion.botPose(bt, botWorking ? "working" : "default", botShading, t, 0.3) || "{}");
    const cx = size / 2;
    const cy = size / 2 + 2 + (pose.hopY || 0) * size;

    ctx.save();
    ctx.translate(cx, cy);
    ctx.rotate(pose.spinRad || 0);
    ctx.scale(pose.scaleX || 1, pose.scaleY || 1);

    // Body silhouette by shape
    const r = 13;
    ctx.beginPath();
    switch (pose.type) {
      case "square":
      case "mech":
        ctx.roundRect(-r, -r, r * 2, r * 2, pose.type === "mech" ? 4 : 6);
        break;
      case "hexagon":
        for (let i = 0; i < 6; i++) {
          const a = (i * Math.PI) / 3 - Math.PI / 6;
          if (i === 0) ctx.moveTo(Math.cos(a) * r, Math.sin(a) * r);
          else ctx.lineTo(Math.cos(a) * r, Math.sin(a) * r);
        }
        ctx.closePath();
        break;
      case "star":
        for (let i = 0; i < 10; i++) {
          const a = (i * Math.PI) / 5 - Math.PI / 2;
          const rr = i % 2 === 0 ? r * 1.1 : r * 0.68;
          if (i === 0) ctx.moveTo(Math.cos(a) * rr, Math.sin(a) * rr);
          else ctx.lineTo(Math.cos(a) * rr, Math.sin(a) * rr);
        }
        ctx.closePath();
        break;
      case "clover":
      case "flower": {
        const lobes = pose.type === "clover" ? 4 : 6;
        for (let i = 0; i <= 48; i++) {
          const a = (i / 48) * Math.PI * 2;
          const rr = r * (0.84 + 0.18 * Math.cos(lobes * a));
          if (i === 0) ctx.moveTo(Math.cos(a) * rr, Math.sin(a) * rr);
          else ctx.lineTo(Math.cos(a) * rr, Math.sin(a) * rr);
        }
        ctx.closePath();
        break;
      }
      case "ghost":
        ctx.arc(0, -2, r * 0.9, Math.PI, 0);
        ctx.lineTo(r * 0.9, r * 0.85);
        ctx.quadraticCurveTo(r * 0.45, r * 0.55, 0, r * 0.85);
        ctx.quadraticCurveTo(-r * 0.45, r * 0.55, -r * 0.9, r * 0.85);
        ctx.closePath();
        break;
      default:
        ctx.arc(0, 0, r, 0, Math.PI * 2);
    }

    // Fabric plush rim vs Plastic glossy shading
    const grad = ctx.createRadialGradient(-4, -5, 2, 0, 0, r * 1.3);
    if (pose.shading === "plastic") {
      grad.addColorStop(0, "#FFFFFF");
      grad.addColorStop(0.28, pose.colorHex || "#6B9AC4");
      grad.addColorStop(1, "#182028");
    } else {
      grad.addColorStop(0, pose.colorHex || "#6B9AC4");
      grad.addColorStop(0.75, "#232A33");
      grad.addColorStop(1, "rgba(255,255,255,0.45)");
    }
    ctx.fillStyle = grad;
    ctx.fill();
    ctx.strokeStyle = pose.shading === "fabric" ? "rgba(255,255,255,0.28)" : "rgba(255,255,255,0.12)";
    ctx.lineWidth = pose.shading === "fabric" ? 1.4 : 0.8;
    ctx.stroke();

    // Living eyes + blink + smile
    const lx = (pose.lookX || 0) * 3.2;
    const ly = (pose.lookY || 0) * 2.2;
    const eyeH = Math.max(0.5, 2.3 * (1 - (pose.blink || 0)));
    ctx.fillStyle = "#0B0B0B";
    ctx.beginPath();
    ctx.ellipse(-4 + lx, -1.5 + ly, 2.0, eyeH, 0, 0, Math.PI * 2);
    ctx.ellipse(4 + lx, -1.5 + ly, 2.0, eyeH, 0, 0, Math.PI * 2);
    ctx.fill();
    if (eyeH > 1.2) {
      ctx.fillStyle = "#FFFFFF";
      ctx.fillRect(-4.7 + lx, -2.5 + ly, 1.1, 1.1);
      ctx.fillRect(3.3 + lx, -2.5 + ly, 1.1, 1.1);
    }

    // Smile
    ctx.strokeStyle = "#0B0B0B";
    ctx.lineWidth = 1.3;
    ctx.lineCap = "round";
    ctx.beginPath();
    ctx.arc(lx * 0.7, 2.2 + ly * 0.5, 2.4 + (pose.smile || 0) * 1.2, 0.15 * Math.PI, 0.85 * Math.PI);
    ctx.stroke();

    ctx.restore();
  }

  function sampleAudioLevel(t) {
    if (analyser && freqData) {
      analyser.getByteFrequencyData(freqData);
      let sum = 0;
      for (let i = 0; i < freqData.length; i++) sum += freqData[i];
      return Math.min(1, (sum / (freqData.length * 140)) * 1.4);
    }
    if (voiceDemoDrive && (voiceOpen || !document.getElementById("palette-backdrop").hidden)) {
      return 0.25 + 0.45 * Math.abs(Math.sin(t * 3.1) * Math.cos(t * 1.7));
    }
    return 0;
  }

  function renderVoiceGlowAndRing(dt, t) {
    if (!window.RelateMotion) return;
    const paletteVisible = !document.getElementById("palette-backdrop").hidden;
    if (!voiceOpen && !paletteVisible) return;

    const rawLvl = sampleAudioLevel(t);
    const proc = voiceState === "processing";
    const res = JSON.parse(window.RelateMotion.stepVoice(dt, rawLvl, voicePanInput, voiceDistInput, voiceState, voiceRingType, voiceEmotion, proc) || "{}");
    const glow = res.glow;
    const ring = res.ring;

    // 1. VoiceBeam along bottom of Command Palette
    const vc = document.getElementById("palette-voice-glow");
    if (vc && paletteVisible && glow) {
      const dpr = window.devicePixelRatio || 1;
      const w = vc.clientWidth || 500;
      const h = 22;
      if (vc.width !== w * dpr) { vc.width = w * dpr; vc.height = h * dpr; }
      const ctx = vc.getContext("2d");
      ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
      ctx.clearRect(0, 0, w, h);
      const colors = ["#6B9AC4", "#8FA8D8", "#D49A6A", "#E06C75", "#D49A6A", "#6B9AC4", "#9BC4E2"];
      (glow.lobes || []).forEach((lv, i) => {
        const cx = ((i + 0.5) / 7) * w;
        const rad = 28 + lv * 52;
        const g = ctx.createRadialGradient(cx, h, 2, cx, h, rad);
        g.addColorStop(0, colors[i % colors.length]);
        g.addColorStop(1, "rgba(10,10,10,0)");
        ctx.globalAlpha = 0.22 + lv * 0.55;
        ctx.fillStyle = g;
        ctx.fillRect(0, 0, w, h);
      });
      if (glow.processing > 0.05) {
        const sx = glow.sweepX * w;
        const sg = ctx.createLinearGradient(sx - 70, 0, sx + 70, 0);
        sg.addColorStop(0, "transparent");
        sg.addColorStop(0.5, "#D49A6A");
        sg.addColorStop(1, "transparent");
        ctx.globalAlpha = glow.processing;
        ctx.fillStyle = sg;
        ctx.fillRect(0, h - 3, w, 3);
      }
      ctx.globalAlpha = 1;
    }

    // 2. VoiceRing + VoicePosition inside Voice Sheet
    const rc = document.getElementById("voice-ring-canvas");
    if (rc && voiceOpen && ring) {
      const size = 210;
      const dpr = window.devicePixelRatio || 1;
      if (rc.width !== size * dpr) { rc.width = size * dpr; rc.height = size * dpr; }
      const ctx = rc.getContext("2d");
      ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
      ctx.clearRect(0, 0, size, size);

      const scaleDist = ring.distance === "large" ? 1.12 : 0.96;
      const cx = size / 2 + (ring.pan || 0) * 24;
      const cy = size / 2;
      const baseR = 64 * scaleDist;

      const palette = ring.type === "mono"
        ? ["#B8B8B8", "#8A8A8A", "#E2E2E2", "#6E6E6E"]
        : ring.emotion === "positive"
        ? ["#6B9AC4", "#82C4A8", "#D49A6A", "#9BC4E2"]
        : ring.emotion === "negative"
        ? ["#E06C75", "#D49A6A", "#C46B8A", "#E09A6C"]
        : ["#6B9AC4", "#D49A6A", "#8FA8D8", "#E2E2E2"];

      (ring.ringAngles || []).forEach((ang, i) => {
        ctx.save();
        ctx.translate(cx, cy);
        ctx.rotate(ang + (ring.pan || 0) * 0.35);
        const rx = baseR * (1 + (ring.ringBend || 0) * 0.14 * Math.sin(t * 4 + i));
        const ry = baseR * (0.72 + (ring.ringBend || 0) * 0.22 * Math.cos(t * 3.5 + i));
        ctx.strokeStyle = palette[i % palette.length];
        ctx.globalAlpha = 0.52 + (ring.level || 0) * 0.38;
        ctx.lineWidth = ring.type === "mono" ? 3.2 : 2.6;
        ctx.beginPath();
        ctx.ellipse(0, 0, rx, ry, 0, 0, Math.PI * 2);
        ctx.stroke();
        ctx.restore();
      });

      const badge = document.getElementById("voice-pos-status");
      if (badge) {
        badge.textContent = `${ring.state} · side: ${ring.side} · dist: ${ring.distance}`;
      }
    }
  }

  function renderDistortionWave(t) {
    const c = document.getElementById("distortion-wave-canvas");
    if (!c || waveStart < 0 || !window.RelateMotion) return;
    const elapsed = t - waveStart;
    const wf = JSON.parse(window.RelateMotion.evalWave(elapsed, waveDuration) || "{}");
    const ctx = c.getContext("2d");
    if (!wf.active) {
      waveStart = -1;
      ctx.clearRect(0, 0, c.width, c.height);
      c.hidden = true;
      return;
    }
    c.hidden = false;
    const dpr = window.devicePixelRatio || 1;
    const w = window.innerWidth, h = window.innerHeight;
    if (c.width !== Math.round(w * dpr) || c.height !== Math.round(h * dpr)) {
      c.width = Math.round(w * dpr);
      c.height = Math.round(h * dpr);
    }
    ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
    ctx.clearRect(0, 0, w, h);

    const ox = waveOrigin.x * w;
    const oy = waveOrigin.y * h;
    const maxR = Math.hypot(w, h) * 1.05;
    const curR = wf.progress * maxR;
    const ab = wf.aberration || 4;

    // Chromatic aberration RGB triple-ring front + glass edge hairline
    const rings = [
      { col: `rgba(107, 154, 196, ${(0.55 * wf.edgeGlow).toFixed(3)})`, dr: -ab },
      { col: `rgba(212, 154, 106, ${(0.65 * wf.edgeGlow).toFixed(3)})`, dr: 0 },
      { col: `rgba(224, 108, 117, ${(0.45 * wf.edgeGlow).toFixed(3)})`, dr: ab },
    ];
    for (const rg of rings) {
      const r = Math.max(2, curR + rg.dr);
      ctx.strokeStyle = rg.col;
      ctx.lineWidth = 3 + wf.swell * 18;
      ctx.beginPath();
      if (waveType === "horizontal") {
        ctx.moveTo(curR + rg.dr, 0);
        ctx.lineTo(curR + rg.dr, h);
      } else {
        ctx.arc(ox, oy, r, 0, Math.PI * 2);
      }
      ctx.stroke();
    }
  }

  function stepGooey(dt) {
    const svg = document.getElementById("gooey-svg-layer");
    if (!svg) return;
    const a = 1 - Math.exp(-12 * dt);
    gooeyTargets.forEach((tgt, i) => {
      const tx = gooeyOpen ? tgt.dx : 0;
      const ty = gooeyOpen ? tgt.dy : 0;
      gooeyCur[i].x += (tx - gooeyCur[i].x) * a;
      gooeyCur[i].y += (ty - gooeyCur[i].y) * a;
      const circ = svg.querySelector(`[data-goo-idx="${i}"]`);
      if (circ) {
        circ.setAttribute("cx", String(188 + gooeyCur[i].x));
        circ.setAttribute("cy", String(128 + gooeyCur[i].y));
      }
      const btn = document.getElementById(tgt.id);
      if (btn) {
        btn.style.transform = `translate(${gooeyCur[i].x.toFixed(1)}px, ${gooeyCur[i].y.toFixed(1)}px)`;
      }
    });
  }

  function stepMagneticAndBorderBeam(dt, t) {
    if (!window.RelateMotion) return;
    // Border beam CSS vars driven by WASM
    const bb = JSON.parse(window.RelateMotion.evalBorderBeam(t) || "{}");
    const root = document.documentElement.style;
    root.setProperty("--bb-angle", `${(bb.angleDeg || 0).toFixed(1)}deg`);
    root.setProperty("--bb-linex", `${((bb.lineX || 0.5) * 100).toFixed(1)}%`);
    root.setProperty("--bb-pulse", (bb.pulse || 0.6).toFixed(3));

    // Magnetic UI elements
    const els = document.querySelectorAll("[data-magnetic]");
    for (const el of els) {
      const id = el.id || el.dataset.magnetic;
      const rect = el.getBoundingClientRect();
      if (rect.width === 0) continue;
      const cx = rect.left + rect.width / 2;
      const cy = rect.top + rect.height / 2;
      const res = JSON.parse(window.RelateMotion.stepMagnetic(id, dt, pointer.x, pointer.y, cx, cy, magneticEnabled) || "{}");
      if (res.x || res.y) {
        el.style.transform = `translate(${res.x.toFixed(2)}px, ${res.y.toFixed(2)}px)`;
      } else if (el.style.transform) {
        el.style.transform = "";
      }
    }

    // Mood recognition step
    const mood = JSON.parse(window.RelateMotion.stepMood(dt, t) || "{}");
    root.setProperty("--mood", (mood.reaction || 0).toFixed(3));
    const hint = document.getElementById("mood-hint");
    if (hint && mood.mood) {
      hint.textContent = mood.mood === "frustrated"
        ? "Stuck? Use the left Explorer to pick any table, or press Ctrl+P to jump."
        : "Looking for a table? Type in the left Explorer or press Ctrl+P.";
    }
  }

  let lastT = performance.now();
  function motionLoop(now) {
    const dt = Math.min(0.05, Math.max(0.001, (now - lastT) / 1000));
    lastT = now;
    const t = (now - startMs) / 1000;

    if (!reducedMotion && window.RelateMotion) {
      stepMagneticAndBorderBeam(dt, t);
      stepGooey(dt);
      renderMetalCTA(t);
      renderMetalHeroText(t);
      renderThinkingOrb(document.getElementById("hero-orb"), orbStates[heroOrbIdx], 64, t);
      renderThinkingOrb(document.getElementById("exp-inline-orb"), botWorking ? "connecting" : "breathing", 20, t);
      renderBotAvatar(document.getElementById("exp-bot-canvas"), t);
      renderVoiceGlowAndRing(dt, t);
      renderDistortionWave(t);
    }
    requestAnimationFrame(motionLoop);
  }

  // Global pointer & click signals for Magnetic UI + Mood Recognition
  window.addEventListener("pointermove", (e) => {
    pointer.x = e.clientX;
    pointer.y = e.clientY;
    if (window.RelateMotion) {
      window.RelateMotion.moodPointer(e.clientX, e.clientY, (performance.now() - startMs) / 1000);
    }
  }, { passive: true });

  window.addEventListener("pointerdown", (e) => {
    if (window.RelateMotion) {
      const onDisabled = Boolean(e.target && e.target.disabled);
      window.RelateMotion.moodClick(e.clientX, e.clientY, (performance.now() - startMs) / 1000, onDisabled);
    }
  }, { passive: true });

  async function toggleMic() {
    if (micStream) {
      micStream.getTracks().forEach((tr) => tr.stop());
      micStream = null;
      analyser = null;
      voiceState = "idle";
      return false;
    }
    try {
      micStream = await navigator.mediaDevices.getUserMedia({ audio: true });
      audioCtx = audioCtx || new (window.AudioContext || window.webkitAudioContext)();
      const src = audioCtx.createMediaStreamSource(micStream);
      analyser = audioCtx.createAnalyser();
      analyser.fftSize = 128;
      src.connect(analyser);
      freqData = new Uint8Array(analyser.frequencyBinCount);
      voiceDemoDrive = false;
      voiceState = "listening";
      return true;
    } catch (_) {
      voiceDemoDrive = true;
      voiceState = "listening";
      return false;
    }
  }

  window.RelateMotionUI = {
    init() {
      initMetalWebGL(document.getElementById("metal-cta-canvas"));

      const heroOrb = document.getElementById("hero-orb");
      if (heroOrb) {
        heroOrb.addEventListener("click", () => {
          heroOrbIdx = (heroOrbIdx + 1) % orbStates.length;
          heroOrb.title = `ThinkingOrb: ${orbStates[heroOrbIdx]} (click to cycle)`;
        });
      }

      const botCanvas = document.getElementById("exp-bot-canvas");
      if (botCanvas) {
        botCanvas.addEventListener("click", () => {
          botIdx = (botIdx + 1) % botTypes.length;
          if (botIdx === 0) botShading = botShading === "fabric" ? "plastic" : "fabric";
          const sub = document.getElementById("exp-bot-sub");
          if (sub) sub.textContent = `${botTypes[botIdx]} · ${botShading}`;
        });
      }

      const gooMain = document.getElementById("goo-main");
      const gooDock = document.getElementById("gooey-dock");
      if (gooMain && gooDock) {
        gooMain.addEventListener("click", () => {
          gooeyOpen = !gooeyOpen;
          gooDock.classList.toggle("is-open", gooeyOpen);
          gooMain.textContent = gooeyOpen ? "×" : "+";
        });
      }

      const btnMag = document.getElementById("btn-mag-toggle");
      if (btnMag) {
        btnMag.addEventListener("click", () => {
          magneticEnabled = !magneticEnabled;
          btnMag.classList.toggle("is-active", magneticEnabled);
        });
      }

      // Voice Ring sheet controls
      const btnVoiceClose = document.getElementById("btn-voice-close");
      if (btnVoiceClose) btnVoiceClose.addEventListener("click", () => this.toggleVoiceSheet(false));
      const btnVoiceMic = document.getElementById("btn-voice-mic");
      if (btnVoiceMic) {
        btnVoiceMic.addEventListener("click", async () => {
          const live = await toggleMic();
          btnVoiceMic.textContent = live ? "Stop Mic" : "Demo Listening";
        });
      }
      const btnVoiceType = document.getElementById("btn-voice-type");
      if (btnVoiceType) {
        btnVoiceType.addEventListener("click", () => {
          voiceRingType = voiceRingType === "ring" ? "mono" : "ring";
          btnVoiceType.textContent = `Type: ${voiceRingType}`;
        });
      }
      const btnVoiceState = document.getElementById("btn-voice-state");
      if (btnVoiceState) {
        const states = ["idle", "listening", "processing", "speaking"];
        btnVoiceState.addEventListener("click", () => {
          voiceState = states[(states.indexOf(voiceState) + 1) % states.length];
          btnVoiceState.textContent = `State: ${voiceState}`;
        });
      }
      const panSlider = document.getElementById("voice-pan-slider");
      if (panSlider) {
        panSlider.addEventListener("input", () => {
          voicePanInput = parseFloat(panSlider.value);
        });
      }

      requestAnimationFrame(motionLoop);
    },

    setWorking(working, label) {
      botWorking = Boolean(working);
      const st = document.getElementById("exp-bot-label");
      if (st) st.textContent = label || (working ? "Analyzing…" : "Ready");
    },

    triggerWave(type = "vertical", ox = 0.5, oy = 0.85) {
      if (reducedMotion) return;
      waveType = type;
      waveOrigin = { x: ox, y: oy };
      waveStart = (performance.now() - startMs) / 1000;
    },

    toggleVoiceSheet(force) {
      voiceOpen = force !== undefined ? Boolean(force) : !voiceOpen;
      const sheet = document.getElementById("voice-sheet");
      if (sheet) sheet.hidden = !voiceOpen;
      if (voiceOpen && voiceState === "idle") voiceState = "listening";
    },
  };
})();
