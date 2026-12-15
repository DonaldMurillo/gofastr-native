(() => {
  'use strict';
  const name = 'gofastr.haptics/v1';
  const impact = { light: 10, medium: 20, heavy: 30, rigid: 15, soft: 12 };
  // Patterns alternate vibration and pause in milliseconds.
  const patterns = { selection: [8], success: [15, 60, 15], warning: [30, 60, 30], error: [40, 50, 40, 50, 40] };
  const supported = () => typeof navigator === 'object' && navigator !== null && typeof navigator.vibrate === 'function';
  const parse = request => {
    if (!request || typeof request !== 'object' || Array.isArray(request) ||
        Object.keys(request).some(key => key !== 'style' && key !== 'intensity')) throw new Error('invalid request');
    const { style, intensity = 0 } = request;
    if (typeof style !== 'string' || !(Object.hasOwn(impact, style) || Object.hasOwn(patterns, style))) throw new Error('invalid style');
    if (typeof intensity !== 'number' || !Number.isFinite(intensity) || intensity < 0 || intensity > 1 ||
        (intensity !== 0 && !Object.hasOwn(impact, style))) throw new Error('invalid intensity');
    return { style, intensity };
  };
  const pattern = ({ style, intensity }) => {
    if (!Object.hasOwn(impact, style)) return patterns[style];
    // The Vibration API has no amplitude, so intensity scales the duration.
    const scale = intensity === 0 ? 1 : 0.5 + intensity;
    return [Math.max(1, Math.round(impact[style] * scale))];
  };
  const perform = async request => {
    const parsed = parse(request);
    // A hidden page cannot vibrate, and browsers without the Vibration API
    // (Safari, desktop browsers) report that nothing played.
    if (!supported() || (typeof document === 'object' && document.visibilityState === 'hidden')) {
      return { status: 'completed', result: { played: false } };
    }
    let played = false;
    try { played = navigator.vibrate(pattern(parsed)) === true; } catch (_) { played = false; }
    return { status: 'completed', result: { played } };
  };
  (window.__gofastr_service_extension_definitions ||= []).push({
    name,
    capabilities: () => ({ [name]: supported() ? 'available' : 'fallback' }),
    perform,
  });
})();
