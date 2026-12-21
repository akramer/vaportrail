/**
 * VaporTrail Charts Library
 * Shared charting utilities for latency visualization
 */
const VaporTrail = (function () {
    'use strict';

    // ============================================
    // HTML UTILITIES
    // ============================================

    /**
     * Escape HTML special characters to prevent XSS
     */
    function escapeHTML(str) {
        return String(str ?? '')
            .replace(/&/g, '&amp;')
            .replace(/</g, '&lt;')
            .replace(/>/g, '&gt;')
            .replace(/"/g, '&quot;')
            .replace(/'/g, '&#39;');
    }

    // ============================================
    // PALETTE & THEME UTILITIES
    // ============================================

    /**
     * Okabe-Ito-inspired accessible palette with strong contrast on both light and dark themes
     */
    const PALETTE = Object.freeze([
        '#0072B2',
        '#D55E00',
        '#009E73',
        '#CC79A7',
        '#E69F00',
        '#56B4E9',
        '#7E57C2',
        '#26A69A'
    ]);

    const TIMEOUT_COLOR_FILL = 'rgba(220, 53, 69, 0.45)';
    const TIMEOUT_COLOR_BORDER = 'rgba(220, 53, 69, 0.85)';
    const TIMEOUT_COLOR_SOLID = '#dc3545';
    // Strictly proportional timeout shading (no non-zero alpha floor) so tiny normal
    // packet loss in large aggregated buckets (e.g. 0.05% in 1h/1d rollups) does not
    // tint the chart red, while heavier loss scales smoothly up to TIMEOUT_WASH_MAX_ALPHA.
    const TIMEOUT_WASH_MAX_ALPHA = 0.55;
    const TIMEOUT_WASH_MIN_ALPHA = 0.005;
    const TIMEOUT_STRIPE_MIN_RATIO = 0.01;
    const TIMEOUT_MARKER_MIN_RATIO = 0.05;
    const RAW_SCATTER_FILL = '#f59e0b';
    const RAW_SCATTER_BORDER = '#92400e';

    function hexToHsl(hex) {
        const clean = String(hex || '#0072B2').replace(/^#/, '');
        const r = parseInt(clean.slice(0, 2), 16) / 255;
        const g = parseInt(clean.slice(2, 4), 16) / 255;
        const b = parseInt(clean.slice(4, 6), 16) / 255;

        const max = Math.max(r, g, b);
        const min = Math.min(r, g, b);
        const l = (max + min) / 2;
        let h = 0;
        let s = 0;

        if (max !== min) {
            const d = max - min;
            s = l > 0.5 ? d / (2 - max - min) : d / (max + min);
            switch (max) {
                case r:
                    h = ((g - b) / d + (g < b ? 6 : 0)) * 60;
                    break;
                case g:
                    h = ((b - r) / d + 2) * 60;
                    break;
                case b:
                    h = ((r - g) / d + 4) * 60;
                    break;
            }
        }

        return {
            h: Math.round(h) % 360,
            s: Math.round(s * 100),
            l: Math.round(l * 100)
        };
    }

    function hslToHex(h, s, l) {
        const hue = ((h % 360) + 360) % 360;
        const sat = Math.max(0, Math.min(100, s)) / 100;
        const light = Math.max(0, Math.min(100, l)) / 100;
        const c = (1 - Math.abs(2 * light - 1)) * sat;
        const x = c * (1 - Math.abs(((hue / 60) % 2) - 1));
        const m = light - c / 2;

        let r = 0;
        let g = 0;
        let b = 0;
        if (hue < 60) {
            r = c; g = x; b = 0;
        } else if (hue < 120) {
            r = x; g = c; b = 0;
        } else if (hue < 180) {
            r = 0; g = c; b = x;
        } else if (hue < 240) {
            r = 0; g = x; b = c;
        } else if (hue < 300) {
            r = x; g = 0; b = c;
        } else {
            r = c; g = 0; b = x;
        }

        const toHex = (v) => Math.round((v + m) * 255).toString(16).padStart(2, '0');
        return `#${toHex(r)}${toHex(g)}${toHex(b)}`.toUpperCase();
    }

    /**
     * Get consistent accessible color identity for series index
     * @param {number} index
     * @returns {{ hex: string, hsl: { h: number, s: number, l: number } }}
     */
    function getSeriesColor(index) {
        const idx = Math.max(0, Math.floor(Number(index) || 0));
        if (idx < PALETTE.length) {
            const hex = PALETTE[idx];
            return { hex, hsl: hexToHsl(hex) };
        }
        // Well-spaced golden-angle hues beyond the 8 base palette colors
        const h = Math.round(((idx - PALETTE.length + 1) * 137.508 + 23) % 360);
        const s = 70;
        const l = 45;
        return {
            hex: hslToHex(h, s, l),
            hsl: { h, s, l }
        };
    }

    /**
     * Detect dark theme via Bootstrap's data-bs-theme attribute
     */
    function isDarkTheme() {
        return typeof document !== 'undefined' &&
            Boolean(document.documentElement) &&
            document.documentElement.getAttribute('data-bs-theme') === 'dark';
    }

    /**
     * Resolve theme-aware chart chrome colors
     */
    function getThemeColors() {
        if (isDarkTheme()) {
            return {
                dark: true,
                text: '#e9ecef',
                mutedText: '#adb5bd',
                grid: 'rgba(255, 255, 255, 0.12)',
                border: 'rgba(255, 255, 255, 0.22)',
                medianLine: 'rgba(248, 249, 250, 0.96)',
                hoverHighlight: 'rgba(86, 180, 233, 0.22)',
                pointHollowBg: '#212529',
                tooltipBg: 'rgba(20, 24, 29, 0.94)',
                tooltipBorder: 'rgba(255, 255, 255, 0.18)',
                tooltipText: '#f8f9fa',
                clipIndicator: '#E69F00'
            };
        }
        return {
            dark: false,
            text: '#212529',
            mutedText: '#6c757d',
            grid: 'rgba(0, 0, 0, 0.08)',
            border: 'rgba(0, 0, 0, 0.18)',
            medianLine: 'rgba(15, 23, 42, 0.94)',
            hoverHighlight: 'rgba(0, 114, 178, 0.14)',
            pointHollowBg: '#ffffff',
            tooltipBg: 'rgba(17, 24, 39, 0.92)',
            tooltipBorder: 'rgba(255, 255, 255, 0.12)',
            tooltipText: '#f8f9fa',
            clipIndicator: '#D55E00'
        };
    }

    const activeCharts = new Set();

    function applyThemeToChart(chart) {
        if (!chart || !chart.options) return;
        const theme = getThemeColors();
        const scales = chart.options.scales || {};

        for (const scaleKey of Object.keys(scales)) {
            const scale = scales[scaleKey];
            if (!scale) continue;
            if (scale.ticks) {
                scale.ticks.color = theme.text;
            }
            if (scale.title) {
                scale.title.color = theme.text;
            }
            if (scale.grid) {
                scale.grid.color = theme.grid;
            }
            if (!scale.border) {
                scale.border = {};
            }
            scale.border.color = theme.border;
        }

        if (chart.options.plugins && chart.options.plugins.legend) {
            if (!chart.options.plugins.legend.labels) {
                chart.options.plugins.legend.labels = {};
            }
            chart.options.plugins.legend.labels.color = theme.text;
        }

        if (chart.options.plugins && chart.options.plugins.tooltip && chart.options.plugins.tooltip.enabled !== false) {
            chart.options.plugins.tooltip.backgroundColor = theme.tooltipBg;
            chart.options.plugins.tooltip.borderColor = theme.tooltipBorder;
            chart.options.plugins.tooltip.borderWidth = 1;
            chart.options.plugins.tooltip.titleColor = theme.tooltipText;
            chart.options.plugins.tooltip.bodyColor = theme.tooltipText;
        }
    }

    if (typeof window !== 'undefined' && typeof window.addEventListener === 'function') {
        window.addEventListener('vaportrail:themechange', function () {
            for (const chart of Array.from(activeCharts)) {
                if (!chart || !chart.canvas || chart.canvas.isConnected === false) {
                    activeCharts.delete(chart);
                    continue;
                }
                try {
                    applyThemeToChart(chart);
                    chart.update('none');
                } catch (_) {
                    activeCharts.delete(chart);
                }
            }
        });
    }

    // ============================================
    // TIME & FORMATTING UTILITIES
    // ============================================

    /**
     * Convert a Date to local ISO string for datetime-local input
     */
    function toLocalISO(d) {
        const offset = d.getTimezoneOffset() * 60000;
        return new Date(d.getTime() - offset).toISOString().slice(0, 19);
    }

    /**
     * Standard time display formats for Chart.js time axis
     */
    const TIME_DISPLAY_FORMATS = {
        millisecond: 'MMM d HH:mm:ss.SSS',
        second: 'MMM d HH:mm:ss',
        minute: 'MMM d HH:mm',
        hour: 'MMM d HH:mm',
        day: 'MMM d',
        week: 'MMM d',
        month: 'MMM yyyy',
        year: 'yyyy'
    };

    /**
     * Format a bucket duration in seconds into a compact human-readable label
     * 0 -> 'Raw', 60 -> '1m', 300 -> '5m', 3600 -> '1h', 86400 -> '1d'
     */
    function formatDurationSeconds(seconds) {
        if (seconds === null || seconds === undefined || !Number.isFinite(Number(seconds))) {
            return 'N/A';
        }
        const s = Math.round(Number(seconds));
        if (s < 0) return 'N/A';
        if (s === 0) return 'Raw';
        if (s < 60) return `${s}s`;
        if (s < 3600) {
            const mins = Math.floor(s / 60);
            const rem = s % 60;
            return rem === 0 ? `${mins}m` : `${mins}m ${rem}s`;
        }
        if (s < 86400) {
            const hours = Math.floor(s / 3600);
            const remMins = Math.floor((s % 3600) / 60);
            const remSecs = s % 60;
            if (remMins === 0 && remSecs === 0) return `${hours}h`;
            if (remSecs === 0) return `${hours}h ${remMins}m`;
            return `${(s / 3600).toFixed(1)}h`;
        }
        const days = Math.floor(s / 86400);
        const remHours = Math.floor((s % 86400) / 3600);
        if (s % 86400 === 0) return `${days}d`;
        if (s % 3600 === 0 && remHours > 0) return `${days}d ${remHours}h`;
        return `${(s / 86400).toFixed(1)}d`;
    }

    /**
     * Format latency in milliseconds with consistent 2-decimal precision
     */
    function formatLatencyMs(ms) {
        if (ms === null || ms === undefined || !Number.isFinite(Number(ms))) {
            return 'N/A';
        }
        const val = Number(ms);
        if (val < 0) return 'N/A';
        return `${val.toFixed(2)} ms`;
    }

    /**
     * Get start/end time from URL parameters
     * Returns null if not present
     */
    function getTimeParamsFromURL() {
        const params = new URLSearchParams(window.location.search);
        const startParam = params.get('start');
        const endParam = params.get('end');
        if (startParam && endParam) {
            const start = new Date(startParam);
            const end = new Date(endParam);
            if (isNaN(start.getTime()) || isNaN(end.getTime())) {
                return null;
            }
            return { start, end };
        }
        return null;
    }

    /**
     * Update URL parameters with new start/end time
     * Set opts.replace = true to use history.replaceState; defaults to pushState
     */
    function updateURLTimeParams(start, end, opts = {}) {
        if (!start || !end) return;
        const url = new URL(window.location);
        url.searchParams.set('start', start.toISOString());
        url.searchParams.set('end', end.toISOString());
        if (opts && opts.replace === true) {
            window.history.replaceState({}, '', url);
        } else {
            window.history.pushState({}, '', url);
        }
    }

    /**
     * Debounce zoom completion callback per chart instance
     */
    function scheduleZoomComplete(chart, onZoomComplete) {
        if (!chart) return;
        if (chart._zoomDebounceTimer) {
            clearTimeout(chart._zoomDebounceTimer);
        }
        chart._zoomDebounceTimer = setTimeout(function () {
            chart._zoomDebounceTimer = null;
            if (!chart || !chart.scales || !chart.scales.x) return;
            if (onZoomComplete) {
                const { min, max } = chart.scales.x;
                onZoomComplete(new Date(min), new Date(max));
            }
        }, 1000);
    }

    /**
     * Plugin to cancel pending zoom timers and unregister chart from theme listener on destroy
     */
    function createZoomCleanupPlugin() {
        return {
            id: 'zoomDebounceCleanup',
            beforeDestroy: (chart) => {
                if (chart._zoomDebounceTimer) {
                    clearTimeout(chart._zoomDebounceTimer);
                    chart._zoomDebounceTimer = null;
                }
                activeCharts.delete(chart);
            }
        };
    }

    // ============================================
    // DATA PROCESSING & SUMMARY STATS
    // ============================================

    function getBucketP5Ms(d) {
        if (!d) return 0;
        if (Array.isArray(d.Percentiles) && d.Percentiles.length === 21) {
            return d.Percentiles[1] / 1e6;
        }
        return (d.P0 ?? d.MinNS ?? 0) / 1e6;
    }

    function getBucketP95Ms(d) {
        if (!d) return 0;
        if (Array.isArray(d.Percentiles) && d.Percentiles.length === 21) {
            return d.Percentiles[19] / 1e6;
        }
        return (d.P100 ?? d.MaxNS ?? 0) / 1e6;
    }

    function getBucketP100Ms(d) {
        if (!d) return 0;
        if (Array.isArray(d.Percentiles) && d.Percentiles.length === 21) {
            return d.Percentiles[20] / 1e6;
        }
        return (d.P100 ?? d.MaxNS ?? 0) / 1e6;
    }

    function getBucketP0Ms(d) {
        if (!d) return 0;
        if (Array.isArray(d.Percentiles) && d.Percentiles.length === 21) {
            return d.Percentiles[0] / 1e6;
        }
        return (d.P0 ?? d.MinNS ?? 0) / 1e6;
    }

    function computeLossPct(probes, timeouts) {
        const p = Number(probes) || 0;
        const t = Number(timeouts) || 0;
        const total = p + t;
        return total > 0 ? (t / total) * 100 : 0;
    }

    function getBucketTimeoutRatio(d) {
        if (!d) return 0;
        const probes = Number(d.ProbeCount) || 0;
        const timeouts = Number(d.TimeoutCount) || 0;
        const total = probes + timeouts;
        if (total <= 0 || timeouts <= 0) return 0;
        return Math.max(0, Math.min(1, timeouts / total));
    }

    /**
     * Calculate suggested Y-axis max from P95 values
     * Uses 95th percentile of P95 values with 10% headroom
     */
    function calculateSuggestedYMax(dataArray) {
        const allP95Values = [];
        for (const data of (dataArray || [])) {
            if (!Array.isArray(data)) continue;
            for (const d of data) {
                if (!d || !d.ProbeCount || d.ProbeCount <= 0) continue;
                const val = getBucketP95Ms(d);
                if (Number.isFinite(val) && val > 0) {
                    allP95Values.push(val);
                }
            }
        }
        if (allP95Values.length === 0) return undefined;
        allP95Values.sort((a, b) => a - b);
        const idx = Math.min(allP95Values.length - 1, Math.floor(allP95Values.length * 0.95));
        return allP95Values[idx] * 1.1;
    }

    /**
     * Compute maximum observed P95 and P100 across datasets
     */
    function computeObservedYExtents(dataArrays) {
        let maxObservedP95 = 0;
        let maxObservedP100 = 0;

        for (const data of (dataArrays || [])) {
            if (!Array.isArray(data)) continue;
            for (const d of data) {
                if (!d || !d.ProbeCount || d.ProbeCount <= 0) continue;
                const p95 = getBucketP95Ms(d);
                const p100 = getBucketP100Ms(d);
                if (Number.isFinite(p95) && p95 > maxObservedP95) maxObservedP95 = p95;
                if (Number.isFinite(p100) && p100 > maxObservedP100) maxObservedP100 = p100;
            }
        }

        return {
            maxObservedP95,
            maxObservedP100,
            maxObserved: Math.max(maxObservedP95, maxObservedP100)
        };
    }

    /**
     * Transform API data to bar chart data format
     * Emits y: null when ProbeCount === 0 or (useLogScale && values <= 0)
     */
    function transformToBarData(data, options = {}) {
        const useLogScale = Boolean(options.useLogScale);
        return (data || []).map(d => {
            const timeMs = new Date(d.Time).getTime();
            const windowMs = (d.WindowSeconds || 60) * 1000;
            const hasPercentiles = Array.isArray(d.Percentiles) && d.Percentiles.length === 21;
            const p5Ms = getBucketP5Ms(d);
            const p95Ms = getBucketP95Ms(d);

            let yVal;
            if (!d.ProbeCount || d.ProbeCount <= 0) {
                yVal = null;
            } else if (useLogScale) {
                if (!Number.isFinite(p95Ms) || p95Ms <= 0) {
                    yVal = null;
                } else {
                    let lowMs = p5Ms;
                    if (!Number.isFinite(lowMs) || lowMs <= 0) {
                        lowMs = null;
                        if (hasPercentiles) {
                            for (let k = 1; k <= 19; k++) {
                                const candidate = d.Percentiles[k] / 1e6;
                                if (Number.isFinite(candidate) && candidate > 0) {
                                    lowMs = candidate;
                                    break;
                                }
                            }
                        }
                    }
                    yVal = (lowMs !== null && lowMs > 0) ? [lowMs, p95Ms] : null;
                }
            } else {
                yVal = [p5Ms, p95Ms];
            }

            return {
                x: timeMs + windowMs / 2, // Shift right by half window to center bar on bucket
                y: yVal,
                originalTime: d.Time,
                originalData: d,
                targetId: options.targetId
            };
        });
    }

    function toLatencyValue(ns, probeCount, useLogScale) {
        if (!probeCount || probeCount <= 0) return null;
        if (ns === null || ns === undefined) return null;
        const ms = ns / 1e6;
        if (!Number.isFinite(ms)) return null;
        if (useLogScale && ms <= 0) return null;
        return ms;
    }

    function weightedQuantile(entries, q) {
        if (!entries || entries.length === 0) return null;
        const sorted = entries.slice().sort((a, b) => a.value - b.value);
        let totalWeight = 0;
        for (const e of sorted) {
            totalWeight += e.weight;
        }
        if (totalWeight <= 0) return null;
        const target = q * totalWeight;
        let cumulative = 0;
        for (const e of sorted) {
            cumulative += e.weight;
            if (cumulative >= target) {
                return e.value;
            }
        }
        return sorted[sorted.length - 1].value;
    }

    /**
     * Compute aggregate summary metrics for a target's API results array
     */
    function computeSummaryStats(data) {
        const empty = {
            hasData: false,
            medianMs: null,
            p95Ms: null,
            p99Ms: null,
            maxMs: null,
            minMs: null,
            totalProbes: 0,
            totalTimeouts: 0,
            lossPct: 0,
            windowSeconds: null,
            latestMedianMs: null,
            latestLossPct: null
        };

        if (!Array.isArray(data) || data.length === 0) {
            return empty;
        }

        let totalProbes = 0;
        let totalTimeouts = 0;
        let minMs = Infinity;
        let maxMs = -Infinity;
        let windowSeconds = null;
        let latestBucket = null;
        let latestTimeMs = -Infinity;
        const distributionSamples = [];

        for (const d of data) {
            if (!d) continue;
            if (windowSeconds === null && typeof d.WindowSeconds === 'number' && Number.isFinite(d.WindowSeconds)) {
                windowSeconds = d.WindowSeconds;
            }

            const probes = Number(d.ProbeCount) || 0;
            const timeouts = Number(d.TimeoutCount) || 0;
            totalProbes += probes;
            totalTimeouts += timeouts;

            if (probes + timeouts > 0) {
                const tMs = new Date(d.Time).getTime();
                if (Number.isFinite(tMs) && tMs >= latestTimeMs) {
                    latestTimeMs = tMs;
                    latestBucket = d;
                }
            }

            if (probes > 0) {
                const bucketMin = getBucketP0Ms(d);
                const bucketMax = getBucketP100Ms(d);
                if (Number.isFinite(bucketMin) && bucketMin < minMs) minMs = bucketMin;
                if (Number.isFinite(bucketMax) && bucketMax > maxMs) maxMs = bucketMax;

                if (Array.isArray(d.Percentiles) && d.Percentiles.length === 21) {
                    // Pool each bucket's 21-point percentile grid weighted by probe count
                    const hasP99 = typeof d.P99 === 'number' && Number.isFinite(d.P99) && d.P99 >= 0;
                    for (let k = 0; k <= 20; k++) {
                        const val = d.Percentiles[k] / 1e6;
                        if (!Number.isFinite(val)) continue;
                        let frac;
                        if (k === 0) {
                            frac = 0.025;
                        } else if (k === 19 && hasP99) {
                            frac = 0.045;
                        } else if (k === 20 && hasP99) {
                            frac = 0.005;
                        } else if (k === 20) {
                            frac = 0.025;
                        } else {
                            frac = 0.05;
                        }
                        distributionSamples.push({ value: val, weight: probes * frac });
                    }
                    if (hasP99) {
                        distributionSamples.push({ value: d.P99 / 1e6, weight: probes * 0.025 });
                    }
                } else {
                    const p50 = (d.P50 ?? d.AvgNS ?? d.MinNS ?? 0) / 1e6;
                    if (Number.isFinite(p50)) {
                        distributionSamples.push({ value: p50, weight: probes });
                    }
                }
            }
        }

        const totalAll = totalProbes + totalTimeouts;
        const hasData = totalAll > 0;
        if (!hasData) {
            return { ...empty, windowSeconds };
        }

        const lossPct = (totalTimeouts / totalAll) * 100;
        const latestTotal = latestBucket ? ((Number(latestBucket.ProbeCount) || 0) + (Number(latestBucket.TimeoutCount) || 0)) : 0;
        const latestLossPct = latestTotal > 0 ? ((Number(latestBucket.TimeoutCount) || 0) / latestTotal) * 100 : null;
        const latestMedianMs = (latestBucket && (Number(latestBucket.ProbeCount) || 0) > 0)
            ? ((latestBucket.P50 ?? latestBucket.AvgNS ?? latestBucket.MinNS ?? 0) / 1e6)
            : null;

        if (totalProbes === 0) {
            return {
                hasData: true,
                medianMs: null,
                p95Ms: null,
                p99Ms: null,
                maxMs: null,
                minMs: null,
                totalProbes: 0,
                totalTimeouts,
                lossPct,
                windowSeconds,
                latestMedianMs: null,
                latestLossPct
            };
        }

        return {
            hasData: true,
            medianMs: weightedQuantile(distributionSamples, 0.50),
            p95Ms: weightedQuantile(distributionSamples, 0.95),
            p99Ms: weightedQuantile(distributionSamples, 0.99),
            maxMs: Number.isFinite(maxMs) ? maxMs : null,
            minMs: Number.isFinite(minMs) ? minMs : null,
            totalProbes,
            totalTimeouts,
            lossPct,
            windowSeconds,
            latestMedianMs,
            latestLossPct
        };
    }

    /**
     * Extract currently hidden dataset labels from a Chart.js instance
     * Pass back into renderLatencyChart({ hiddenLabels }) to preserve legend state across redraws
     */
    function getHiddenLabels(chart) {
        if (!chart || !chart.data || !Array.isArray(chart.data.datasets)) {
            return [];
        }
        const hidden = [];
        chart.data.datasets.forEach((ds, index) => {
            if (ds && ds.label !== undefined && !chart.isDatasetVisible(index)) {
                hidden.push(ds.label);
            }
        });
        return hidden;
    }

    function normalizeHiddenLabels(hiddenLabels) {
        if (hiddenLabels instanceof Set) return hiddenLabels;
        if (Array.isArray(hiddenLabels)) return new Set(hiddenLabels);
        return new Set();
    }

    // ============================================
    // CHART PLUGINS
    // ============================================

    function computeBucketPixelSpan(xScale, point, fallbackBar) {
        if (point && point.originalData && Number.isFinite(point.x)) {
            const windowMs = (point.originalData.WindowSeconds || 60) * 1000;
            const startPixel = xScale.getPixelForValue(point.x - windowMs / 2);
            const endPixel = xScale.getPixelForValue(point.x + windowMs / 2);
            const computedWidth = Math.abs(endPixel - startPixel);
            if (Number.isFinite(computedWidth) && computedWidth > 0) {
                return {
                    x: Math.min(startPixel, endPixel),
                    width: computedWidth,
                    center: (startPixel + endPixel) / 2
                };
            }
        }
        if (fallbackBar && Number.isFinite(fallbackBar.x) && Number.isFinite(fallbackBar.width) && fallbackBar.width > 0) {
            return {
                x: fallbackBar.x - fallbackBar.width / 2,
                width: fallbackBar.width,
                center: fallbackBar.x
            };
        }
        return null;
    }

    /**
     * Create timeout background plugin - draws capped red background wash based on timeout percentage
     * plus crisp 4px per-target top indicator stripes so operators can identify which target timed out
     */
    function createTimeoutBackgroundPlugin(data = null, datasetIndex = null, options = {}) {
        const collectTimeoutBuckets = (chart) => {
            const { chartArea, scales } = chart;
            if (!chartArea || !scales || !scales.x) return null;
            const xScale = scales.x;

            const datasetsToProcess = [];
            if (datasetIndex !== null && datasetIndex !== undefined) {
                datasetsToProcess.push({ dsIndex: datasetIndex, fallbackData: data });
            } else {
                chart.data.datasets.forEach((_, dsIndex) => {
                    datasetsToProcess.push({ dsIndex, fallbackData: dsIndex === 0 ? data : null });
                });
            }

            const barDatasetCount = chart.data.datasets.filter((_, idx) => {
                const m = chart.getDatasetMeta(idx);
                return m && m.type === 'bar';
            }).length;
            const isMulti = Boolean(options.multiTarget) || (datasetIndex === null && barDatasetCount > 1);

            // Collect max timeout percentage per bucket so washes never over-saturate past alpha 0.45
            const bucketWashes = new Map();
            const topStripes = [];

            for (const { dsIndex, fallbackData } of datasetsToProcess) {
                if (!chart.isDatasetVisible(dsIndex)) continue;
                const meta = chart.getDatasetMeta(dsIndex);
                if (!meta || meta.hidden || meta.type !== 'bar') continue;
                const dataset = chart.data.datasets[dsIndex];

                meta.data.forEach((bar, i) => {
                    const point = dataset && dataset.data ? dataset.data[i] : null;
                    const d = (point && point.originalData) || (fallbackData ? fallbackData[i] : null);
                    if (!d) return;

                    const timeoutPct = getBucketTimeoutRatio(d);
                    if (timeoutPct <= 0) return;

                    const span = computeBucketPixelSpan(xScale, point, bar);
                    if (!span || !Number.isFinite(span.x) || !Number.isFinite(span.width) || span.width <= 0) return;

                    const bucketKey = (point && point.originalTime)
                        ? `${point.originalTime}_${d.WindowSeconds || 60}`
                        : `${Math.round(span.x)}_${Math.round(span.width)}`;
                    const existing = bucketWashes.get(bucketKey);
                    if (!existing || timeoutPct > existing.timeoutPct) {
                        bucketWashes.set(bucketKey, { x: span.x, width: span.width, timeoutPct });
                    }

                    if (timeoutPct >= TIMEOUT_STRIPE_MIN_RATIO) {
                        topStripes.push({
                            dsIndex,
                            x: span.x,
                            width: Math.max(1, span.width),
                            color: isMulti ? getSeriesColor(dsIndex).hex : TIMEOUT_COLOR_SOLID,
                            timeoutPct
                        });
                    }
                });
            }

            return { isMulti, bucketWashes, topStripes };
        };

        return {
            id: 'customCanvasBackgroundColor',
            beforeDatasetsDraw: (chart) => {
                const collected = collectTimeoutBuckets(chart);
                if (!collected || collected.bucketWashes.size === 0) return;
                const { ctx, chartArea } = chart;

                ctx.save();
                ctx.beginPath();
                ctx.rect(chartArea.left, chartArea.top, chartArea.right - chartArea.left, chartArea.bottom - chartArea.top);
                ctx.clip();

                // Strictly proportional crimson wash (zero floor) capped at TIMEOUT_WASH_MAX_ALPHA
                for (const wash of collected.bucketWashes.values()) {
                    const alpha = wash.timeoutPct * TIMEOUT_WASH_MAX_ALPHA;
                    if (alpha < TIMEOUT_WASH_MIN_ALPHA) continue;
                    ctx.fillStyle = `rgba(220, 53, 69, ${alpha.toFixed(3)})`;
                    ctx.fillRect(wash.x, chartArea.top, wash.width, chartArea.bottom - chartArea.top);
                }

                ctx.restore();
            },
            afterDatasetsDraw: (chart) => {
                const collected = collectTimeoutBuckets(chart);
                if (!collected || collected.topStripes.length === 0) return;
                const { ctx, chartArea } = chart;

                ctx.save();
                ctx.beginPath();
                ctx.rect(chartArea.left, chartArea.top, chartArea.right - chartArea.left, chartArea.bottom - chartArea.top);
                ctx.clip();

                // Draw proportional-opacity 4px top indicator stripes only for >= 1% loss
                const stripeHeight = 4;
                const stripePitch = 5;
                for (const stripe of collected.topStripes) {
                    const yPos = collected.isMulti ? (chartArea.top + stripe.dsIndex * stripePitch) : chartArea.top;
                    if (yPos + stripeHeight > chartArea.bottom) continue;
                    ctx.globalAlpha = Math.max(0, Math.min(1, stripe.timeoutPct));
                    ctx.fillStyle = stripe.color;
                    ctx.fillRect(stripe.x, yPos, stripe.width, stripeHeight);
                }

                ctx.restore();
            }
        };
    }

    /**
     * Create packet loss overlay plugin for Multi-Target Line Charts:
     * Draws strictly proportional crimson wash, proportional 4px per-target top loss stripes
     * for >= 1% loss, and hollow red markers for 100% timeout buckets where lines break (y === null)
     */
    function createLineTimeoutPlugin() {
        const collectLineTimeouts = (chart) => {
            const { chartArea, scales } = chart;
            if (!chartArea || !scales || !scales.x) return null;
            const xScale = scales.x;

            const bucketWashes = new Map();
            const topStripes = [];

            chart.data.datasets.forEach((dataset, dsIndex) => {
                if (!chart.isDatasetVisible(dsIndex)) return;
                const meta = chart.getDatasetMeta(dsIndex);
                if (!meta || meta.hidden || meta.type !== 'line') return;

                (dataset.data || []).forEach((point) => {
                    const d = point && point.originalData;
                    const timeoutPct = getBucketTimeoutRatio(d);
                    if (timeoutPct <= 0) return;

                    const span = computeBucketPixelSpan(xScale, point, null);
                    if (!span || !Number.isFinite(span.x) || !Number.isFinite(span.width) || span.width <= 0) return;

                    const bucketKey = point.originalTime
                        ? `${point.originalTime}_${d.WindowSeconds || 60}`
                        : `${Math.round(span.x)}_${Math.round(span.width)}`;
                    const existing = bucketWashes.get(bucketKey);
                    if (!existing || timeoutPct > existing.timeoutPct) {
                        bucketWashes.set(bucketKey, { x: span.x, width: span.width, timeoutPct });
                    }

                    if (timeoutPct >= TIMEOUT_STRIPE_MIN_RATIO) {
                        topStripes.push({
                            dsIndex,
                            x: span.x,
                            width: Math.max(1, span.width),
                            color: getSeriesColor(dsIndex).hex,
                            timeoutPct
                        });
                    }
                });
            });

            return { bucketWashes, topStripes };
        };

        return {
            id: 'multiTargetLineTimeout',
            beforeDatasetsDraw: (chart) => {
                const collected = collectLineTimeouts(chart);
                if (!collected || collected.bucketWashes.size === 0) return;
                const { ctx, chartArea } = chart;

                ctx.save();
                ctx.beginPath();
                ctx.rect(chartArea.left, chartArea.top, chartArea.right - chartArea.left, chartArea.bottom - chartArea.top);
                ctx.clip();

                for (const wash of collected.bucketWashes.values()) {
                    const alpha = wash.timeoutPct * TIMEOUT_WASH_MAX_ALPHA;
                    if (alpha < TIMEOUT_WASH_MIN_ALPHA) continue;
                    ctx.fillStyle = `rgba(220, 53, 69, ${alpha.toFixed(3)})`;
                    ctx.fillRect(wash.x, chartArea.top, wash.width, chartArea.bottom - chartArea.top);
                }

                ctx.restore();
            },
            afterDatasetsDraw: (chart) => {
                const { ctx, chartArea, scales } = chart;
                if (!chartArea || !scales || !scales.x) return;
                const xScale = scales.x;
                const theme = getThemeColors();
                const collected = collectLineTimeouts(chart);

                ctx.save();
                ctx.beginPath();
                ctx.rect(chartArea.left, chartArea.top, chartArea.right - chartArea.left, chartArea.bottom - chartArea.top);
                ctx.clip();

                // Draw proportional-opacity 4px per-target top loss stripes above lines (only >= 1% loss)
                if (collected && collected.topStripes.length > 0) {
                    const stripeHeight = 4;
                    const stripePitch = 5;
                    for (const stripe of collected.topStripes) {
                        const yPos = chartArea.top + stripe.dsIndex * stripePitch;
                        if (yPos + stripeHeight > chartArea.bottom) continue;
                        ctx.globalAlpha = Math.max(0, Math.min(1, stripe.timeoutPct));
                        ctx.fillStyle = stripe.color;
                        ctx.fillRect(stripe.x, yPos, stripe.width, stripeHeight);
                    }
                    ctx.globalAlpha = 1;
                }

                // Draw hollow red-ringed markers along bottom edge for 100%-timeout points (where y is null)
                chart.data.datasets.forEach((dataset, dsIndex) => {
                    if (!chart.isDatasetVisible(dsIndex)) return;
                    const meta = chart.getDatasetMeta(dsIndex);
                    if (!meta || meta.hidden || meta.type !== 'line') return;

                    (dataset.data || []).forEach((point) => {
                        const d = point && point.originalData;
                        if (!d || (d.ProbeCount || 0) > 0 || !(d.TimeoutCount > 0)) return;
                        if (!Number.isFinite(point.x)) return;

                        const px = xScale.getPixelForValue(point.x);
                        const py = chartArea.bottom - 7;
                        if (!Number.isFinite(px) || px < chartArea.left - 6 || px > chartArea.right + 6) return;

                        ctx.beginPath();
                        ctx.arc(px, py, 3.5, 0, Math.PI * 2);
                        ctx.fillStyle = theme.pointHollowBg;
                        ctx.fill();
                        ctx.lineWidth = 2;
                        ctx.strokeStyle = TIMEOUT_COLOR_SOLID;
                        ctx.stroke();
                    });
                });

                ctx.restore();
            }
        };
    }

    /**
     * Create median line plugin - draws P50 line on each bar
     */
    function createMedianLinePlugin(data, options = {}) {
        const datasetIndex = options.datasetIndex || 0;
        const hue = options.hue;
        const saturation = options.saturation;
        const pluginId = options.pluginId || 'medianLine';

        return {
            id: pluginId,
            afterDatasetsDraw: (chart) => {
                const meta = chart.getDatasetMeta(datasetIndex);
                if (!meta || meta.hidden || !chart.isDatasetVisible(datasetIndex)) return;

                const { ctx, scales, chartArea } = chart;
                if (!chartArea || !scales || !scales.y) return;

                const dark = isDarkTheme();
                const isLog = scales.y.type === 'logarithmic';
                const theme = getThemeColors();

                ctx.save();
                ctx.beginPath();
                ctx.rect(chartArea.left, chartArea.top, chartArea.right - chartArea.left, chartArea.bottom - chartArea.top);
                ctx.clip();

                if (hue !== undefined) {
                    const sat = saturation !== undefined ? Math.min(100, Math.max(55, saturation + 10)) : 90;
                    const lightness = dark ? 76 : 24;
                    ctx.strokeStyle = `hsla(${hue}, ${sat}%, ${lightness}%, 0.95)`;
                } else {
                    ctx.strokeStyle = theme.medianLine;
                }
                ctx.lineWidth = 2.5;

                (data || []).forEach((d, idx) => {
                    if (!d || !d.ProbeCount || d.ProbeCount <= 0) return;
                    const bar = meta.data[idx];
                    if (!bar) return;

                    const medianVal = (d.P50 || 0) / 1e6;
                    if (isLog && medianVal <= 0) return;
                    const medianY = scales.y.getPixelForValue(medianVal);
                    const width = bar.width;
                    if (!Number.isFinite(medianY) || !Number.isFinite(bar.x) || !Number.isFinite(width) || width <= 0) return;
                    const x = bar.x - width / 2;

                    ctx.beginPath();
                    ctx.moveTo(x, medianY);
                    ctx.lineTo(x + width, medianY);
                    ctx.stroke();
                });
                ctx.restore();
            }
        };
    }

    /**
     * Create hover highlight plugin - subtle accessible highlight on hovered column
     */
    function createHoverHighlightPlugin() {
        return {
            id: 'hoverHighlight',
            afterDatasetsDraw: (chart) => {
                const activeElements = chart.getActiveElements();
                if (!activeElements || activeElements.length === 0) return;
                const { ctx, chartArea } = chart;
                if (!chartArea) return;

                // Prefer a bar element if present so hover band matches bucket width
                const barActive = activeElements.find(el => {
                    const meta = chart.getDatasetMeta(el.datasetIndex);
                    return meta && meta.type === 'bar';
                }) || activeElements[0];

                const x = barActive.element.x;
                const width = barActive.element.width;
                if (!Number.isFinite(x) || !Number.isFinite(width) || width <= 0) return;

                const theme = getThemeColors();
                ctx.save();
                ctx.beginPath();
                ctx.rect(chartArea.left, chartArea.top, chartArea.right - chartArea.left, chartArea.bottom - chartArea.top);
                ctx.clip();
                ctx.fillStyle = theme.hoverHighlight;
                ctx.fillRect(x - width / 2, chartArea.top, width, chartArea.bottom - chartArea.top);
                ctx.restore();
            }
        };
    }

    /**
     * Create bar width fix plugin - ensures bars have exact pixel widths based on time window
     * and keeps 100%-timeout buckets (y: null) hoverable for tooltip inspection without affecting log scale
     */
    function createBarWidthFixPlugin() {
        const applyBarGeometry = (chart) => {
            const xScale = chart.scales && chart.scales.x;
            const chartArea = chart.chartArea;
            if (!xScale) return;

            chart.data.datasets.forEach((dataset, datasetIndex) => {
                if (chart.config.type !== 'bar') return;
                const meta = chart.getDatasetMeta(datasetIndex);
                if (!meta || meta.type !== 'bar') return;

                meta.data.forEach((bar, index) => {
                    const dataPoint = dataset.data[index];
                    if (!dataPoint || !dataPoint.originalData) return;

                    const windowMs = (dataPoint.originalData.WindowSeconds || 60) * 1000;
                    const centerTime = dataPoint.x;
                    const startTime = centerTime - windowMs / 2;
                    const endTime = centerTime + windowMs / 2;

                    const startPixel = xScale.getPixelForValue(startTime);
                    const endPixel = xScale.getPixelForValue(endTime);
                    const exactWidth = Math.abs(endPixel - startPixel);
                    const centerPixel = (startPixel + endPixel) / 2;

                    if (Number.isFinite(exactWidth) && exactWidth > 0) {
                        bar.width = Math.max(exactWidth, 1);
                    }

                    // Keep 100% timeout bars (y: null) hoverable in X-range while drawing zero-height transparent bar
                    const d = dataPoint.originalData;
                    if (bar.skip && d.ProbeCount === 0 && (d.TimeoutCount || 0) > 0 && chartArea && Number.isFinite(centerPixel) && Number.isFinite(exactWidth) && exactWidth > 0) {
                        bar.x = centerPixel;
                        bar.y = chartArea.bottom;
                        bar.base = chartArea.bottom;
                        bar.height = 0;
                        bar.skip = false;
                        if (bar.$animations) {
                            delete bar.$animations;
                        }
                    }
                });
            });
        };

        return {
            id: 'barWidthFix',
            afterDatasetsUpdate: applyBarGeometry,
            beforeDatasetsDraw: applyBarGeometry
        };
    }

    /**
     * Draw a subtle upward triangle cap tick at the top edge of any heatmap bar clipped by suggestedYMax
     */
    function createYClippedIndicatorPlugin(multiTarget) {
        return {
            id: 'yClippedIndicator',
            afterDatasetsDraw: (chart) => {
                const metaInfo = chart.$vtMeta;
                if (!metaInfo || !metaInfo.yClipped) return;
                const { ctx, chartArea, scales } = chart;
                if (!chartArea || !scales || !scales.y || scales.y.type === 'logarithmic') return;

                const axisTopValue = scales.y.max;
                if (!Number.isFinite(axisTopValue)) return;

                const theme = getThemeColors();
                ctx.save();
                ctx.beginPath();
                ctx.rect(chartArea.left, chartArea.top, chartArea.right - chartArea.left, chartArea.bottom - chartArea.top);
                ctx.clip();

                chart.data.datasets.forEach((dataset, dsIndex) => {
                    if (!chart.isDatasetVisible(dsIndex)) return;
                    const meta = chart.getDatasetMeta(dsIndex);
                    if (!meta || meta.hidden || meta.type !== 'bar') return;

                    const capColor = multiTarget ? getSeriesColor(dsIndex).hex : theme.clipIndicator;
                    ctx.fillStyle = capColor;

                    meta.data.forEach((bar, i) => {
                        const point = dataset.data[i];
                        const d = point && point.originalData;
                        if (!d || !d.ProbeCount || d.ProbeCount <= 0) return;

                        const p95Ms = getBucketP95Ms(d);
                        if (!Number.isFinite(p95Ms) || p95Ms <= axisTopValue) return;
                        if (!Number.isFinite(bar.x) || !Number.isFinite(bar.width) || bar.width <= 0) return;
                        if (bar.x < chartArea.left - bar.width || bar.x > chartArea.right + bar.width) return;

                        const halfW = Math.min(Math.max(bar.width * 0.35, 2.5), 4.5);
                        const tipY = chartArea.top + 1;
                        const baseY = chartArea.top + 6;

                        ctx.beginPath();
                        ctx.moveTo(bar.x, tipY);
                        ctx.lineTo(bar.x - halfW, baseY);
                        ctx.lineTo(bar.x + halfW, baseY);
                        ctx.closePath();
                        ctx.fill();
                        ctx.lineWidth = 0.75;
                        ctx.strokeStyle = theme.pointHollowBg;
                        ctx.stroke();
                    });
                });

                ctx.restore();
            }
        };
    }

    function chartHasAnyData(chart) {
        if (!chart || !chart.data || !Array.isArray(chart.data.datasets)) return false;
        for (const ds of chart.data.datasets) {
            if (!ds || !Array.isArray(ds.data) || ds.data.length === 0) continue;
            for (const pt of ds.data) {
                if (pt === null || pt === undefined) continue;
                if (pt.originalData) {
                    if ((pt.originalData.ProbeCount || 0) > 0 || (pt.originalData.TimeoutCount || 0) > 0) {
                        return true;
                    }
                    continue;
                }
                if (pt.isTimeout) return true;
                if (Array.isArray(pt.y)) {
                    if (pt.y.some(v => typeof v === 'number' && Number.isFinite(v))) return true;
                } else if (typeof pt.y === 'number' && Number.isFinite(pt.y)) {
                    return true;
                } else if (typeof pt === 'number' && Number.isFinite(pt)) {
                    return true;
                }
            }
        }
        return false;
    }

    /**
     * Built-in empty-data overlay plugin: draws a centered theme-aware message when there is no data
     */
    function createNoDataOverlayPlugin() {
        return {
            id: 'noDataOverlay',
            afterDraw: (chart) => {
                if (chartHasAnyData(chart)) return;
                const { ctx, chartArea, width, height } = chart;
                if (!ctx) return;

                const theme = getThemeColors();
                const cx = chartArea ? (chartArea.left + chartArea.right) / 2 : width / 2;
                const cy = chartArea ? (chartArea.top + chartArea.bottom) / 2 : height / 2;

                ctx.save();
                ctx.fillStyle = theme.mutedText;
                ctx.font = '500 14px system-ui, -apple-system, "Segoe UI", Roboto, sans-serif';
                ctx.textAlign = 'center';
                ctx.textBaseline = 'middle';
                ctx.fillText('No data for this time range', cx, cy);
                ctx.restore();
            }
        };
    }

    // ============================================
    // GRADIENT BUILDERS
    // ============================================

    /**
     * Create heatmap gradient for a bar
     * Theme-aware and safe for logarithmic Y-axes
     * @param {CanvasRenderingContext2D} ctx - Canvas context
     * @param {Object} scales - Chart scales
     * @param {Object} d - Data point with Percentiles array
     * @param {Object} options - { hue: number (optional), saturation: number (optional), alpha: number (optional) }
     */
    function createHeatmapGradient(ctx, scales, d, options = {}) {
        const hue = options.hue;
        const saturation = options.saturation;
        const alpha = options.alpha !== undefined ? options.alpha : 1.0;
        const dark = isDarkTheme();

        if (!d || !d.ProbeCount || d.ProbeCount <= 0) {
            return 'rgba(0,0,0,0)';
        }

        const isLog = Boolean(scales && scales.y && scales.y.type === 'logarithmic');
        const sat = saturation !== undefined ? Math.max(50, Math.min(90, saturation)) : 80;

        if (!Array.isArray(d.Percentiles) || d.Percentiles.length !== 21) {
            if (hue !== undefined) {
                return `hsla(${hue}, ${sat}%, ${dark ? 55 : 42}%, ${alpha})`;
            }
            return dark ? `rgba(203, 213, 225, ${alpha})` : `rgba(51, 65, 85, ${alpha})`;
        }

        const pValues = d.Percentiles.map(v => v / 1e6);
        let p5Val = pValues[1];
        const p95Val = pValues[19];

        if (isLog) {
            if (!Number.isFinite(p95Val) || p95Val <= 0) {
                return 'rgba(0,0,0,0)';
            }
            if (!Number.isFinite(p5Val) || p5Val <= 0) {
                p5Val = null;
                for (let i = 1; i <= 19; i++) {
                    if (Number.isFinite(pValues[i]) && pValues[i] > 0) {
                        p5Val = pValues[i];
                        break;
                    }
                }
                if (p5Val === null) return 'rgba(0,0,0,0)';
            }
        }

        const topY = scales.y.getPixelForValue(p95Val);
        const bottomY = scales.y.getPixelForValue(p5Val);

        if (!Number.isFinite(topY) || !Number.isFinite(bottomY) || Math.abs(topY - bottomY) < 0.1) {
            if (hue !== undefined) {
                return `hsla(${hue}, ${sat}%, ${dark ? 56 : 40}%, ${alpha})`;
            }
            return dark ? `rgba(203, 213, 225, ${alpha})` : `rgba(51, 65, 85, ${alpha})`;
        }

        const gradient = ctx.createLinearGradient(0, topY, 0, bottomY);

        const stops = [];
        for (let i = 1; i <= 19; i++) {
            const val = pValues[i];
            if (!Number.isFinite(val) || (isLog && val <= 0)) continue;
            const y = scales.y.getPixelForValue(val);
            if (!Number.isFinite(y)) continue;
            let stop = (y - topY) / (bottomY - topY);
            if (!Number.isFinite(stop)) continue;
            stop = Math.max(0, Math.min(1, stop));

            // Distance from median (i=10) with exponential falloff
            const dist = Math.abs(i - 10) / 9;
            const curve = Math.pow(dist, 0.7);

            let lightness;
            if (hue !== undefined) {
                // Multi-target: vibrant core fading into background
                lightness = dark ? (58 - curve * 30) : (36 + curve * 48);
            } else {
                // Single-target neutral slate: dark core on light bg, luminous core on dark bg
                lightness = dark ? (72 - curve * 42) : (30 + curve * 58);
            }
            const stopAlpha = alpha * (1 - curve * 0.55);
            stops.push({ stop, lightness, alpha: stopAlpha, dist });
        }

        stops.sort((a, b) => a.stop - b.stop);
        const uniqueStops = [];
        if (stops.length > 0) {
            let current = stops[0];
            for (let k = 1; k < stops.length; k++) {
                const next = stops[k];
                if (Math.abs(next.stop - current.stop) < 1e-5) {
                    // Prefer stop closer to median
                    if (next.dist < current.dist) {
                        current = next;
                    }
                } else {
                    uniqueStops.push(current);
                    current = next;
                }
            }
            uniqueStops.push(current);
        }

        if (uniqueStops.length === 0) {
            if (hue !== undefined) {
                return `hsla(${hue}, ${sat}%, ${dark ? 56 : 40}%, ${alpha})`;
            }
            return dark ? `rgba(203, 213, 225, ${alpha})` : `rgba(51, 65, 85, ${alpha})`;
        }

        uniqueStops.forEach(s => {
            if (hue !== undefined) {
                gradient.addColorStop(s.stop, `hsla(${hue}, ${sat}%, ${s.lightness.toFixed(1)}%, ${s.alpha.toFixed(3)})`);
            } else {
                const gray = Math.round(255 * (s.lightness / 100));
                gradient.addColorStop(s.stop, `rgba(${gray}, ${gray}, ${gray}, ${s.alpha.toFixed(3)})`);
            }
        });

        return gradient;
    }

    // ============================================
    // EXTERNAL & BUILT-IN TOOLTIPS
    // ============================================

    /**
     * Clamp external tooltip strictly inside chart container horizontally AND vertically
     */
    function positionExternalTooltip(tooltipEl, chart, tooltipModel) {
        tooltipEl.style.maxHeight = 'calc(100% - 12px)';
        tooltipEl.style.overflowY = 'auto';

        // Reveal hidden to measure actual offsetWidth / offsetHeight
        tooltipEl.style.visibility = 'hidden';
        tooltipEl.style.display = 'block';

        const chartArea = chart.chartArea || { left: 0, top: 0, right: chart.width, bottom: chart.height };
        const tooltipWidth = tooltipEl.offsetWidth || 0;
        const tooltipHeight = tooltipEl.offsetHeight || 0;
        const offset = Math.max(12, Math.min(24, chart.width * 0.04));
        const caretX = Number.isFinite(tooltipModel.caretX) ? tooltipModel.caretX : chartArea.left;
        const caretY = Number.isFinite(tooltipModel.caretY) ? tooltipModel.caretY : chartArea.top;

        const minLeft = chartArea.left + 4;
        const maxLeft = Math.max(minLeft, chart.width - tooltipWidth - 4);
        let targetLeft = caretX - offset - tooltipWidth;
        if (targetLeft < minLeft) {
            targetLeft = caretX + offset;
        }
        targetLeft = Math.max(minLeft, Math.min(maxLeft, targetLeft));

        const minTop = chartArea.top + 4;
        const maxTop = Math.max(minTop, chart.height - tooltipHeight - 4);
        let targetTop = caretY - tooltipHeight / 2;
        targetTop = Math.max(minTop, Math.min(maxTop, targetTop));

        tooltipEl.style.left = `${Math.round(targetLeft)}px`;
        tooltipEl.style.right = 'auto';
        tooltipEl.style.top = `${Math.round(targetTop)}px`;
        tooltipEl.style.bottom = 'auto';
        tooltipEl.style.visibility = 'visible';
    }

    /**
     * Create external tooltip handler for detailed single-target percentile display
     */
    function createExternalTooltipHandler(tooltipEl, data) {
        return function (context) {
            const tooltipModel = context.tooltip;
            if (tooltipModel.opacity === 0) {
                tooltipEl.style.display = 'none';
                return;
            }

            if (tooltipModel.dataPoints && tooltipModel.dataPoints.length > 0) {
                const points = tooltipModel.dataPoints.map(dp => ({
                    dp,
                    raw: context.chart.data.datasets[dp.datasetIndex].data[dp.dataIndex]
                })).filter(entry => Boolean(entry.raw));

                if (points.length === 0) {
                    tooltipEl.style.display = 'none';
                    return;
                }

                const aggEntry = points.find(p => p.raw && p.raw.originalData);
                const rawEntries = points.filter(p => p.raw && !p.raw.originalData);

                let content = '';
                if (aggEntry) {
                    const barData = aggEntry.raw;
                    const originalData = barData.originalData;
                    const probes = Number(originalData.ProbeCount) || 0;
                    const timeouts = Number(originalData.TimeoutCount) || 0;
                    const lossPct = computeLossPct(probes, timeouts);
                    const winLabel = originalData.WindowSeconds !== undefined
                        ? formatDurationSeconds(originalData.WindowSeconds)
                        : null;

                    if (barData.originalTime) {
                        content += `<div style="font-weight:bold; margin-bottom:4px;">${escapeHTML(new Date(barData.originalTime).toLocaleString())}</div>`;
                    }
                    if (winLabel) {
                        content += `<div style="opacity:0.8; margin-bottom:5px;">Window: ${escapeHTML(winLabel)}</div>`;
                    }

                    if (probes === 0) {
                        content += `<div style="color:#f87171; font-weight:bold;">Latency: N/A (100% timeout)</div>`;
                    } else if (Array.isArray(originalData.Percentiles) && originalData.Percentiles.length === 21) {
                        for (let k = 10; k >= 0; k--) {
                            const p = k * 10;
                            const idx = k * 2;
                            const val = originalData.Percentiles[idx] / 1e6;
                            content += `<div>P${p}: ${escapeHTML(formatLatencyMs(val))}</div>`;
                        }
                    } else {
                        content += `<div>Max: ${escapeHTML(formatLatencyMs(getBucketP100Ms(originalData)))}</div>`;
                        content += `<div>Median: ${escapeHTML(formatLatencyMs((originalData.P50 || 0) / 1e6))}</div>`;
                        content += `<div>Min: ${escapeHTML(formatLatencyMs(getBucketP0Ms(originalData)))}</div>`;
                    }

                    content += `<hr style="border: 0; border-top: 1px solid rgba(255,255,255,0.25); margin: 5px 0;">`;
                    content += `<div>Success: ${probes}</div>`;
                    content += `<div>Timeout: ${timeouts} (${lossPct.toFixed(1)}%)</div>`;

                    if (rawEntries.length > 0 && rawEntries.length <= 3) {
                        content += `<hr style="border: 0; border-top: 1px solid rgba(255,255,255,0.25); margin: 5px 0;">`;
                        for (const re of rawEntries) {
                            if (re.raw.isTimeout) {
                                content += `<div style="color:#f87171;">Raw Timeout</div>`;
                            } else if (typeof re.raw.y === 'number' && Number.isFinite(re.raw.y)) {
                                content += `<div>Raw Probe: ${escapeHTML(formatLatencyMs(re.raw.y))}</div>`;
                            }
                        }
                    }
                } else {
                    // Only raw scatter / raw timeout point(s)
                    const firstRaw = rawEntries[0].raw;
                    const ts = firstRaw.originalTime || firstRaw.x;
                    if (ts !== undefined) {
                        content += `<div style="font-weight:bold; margin-bottom:5px;">${escapeHTML(new Date(ts).toLocaleString())}</div>`;
                    }
                    content += `<div style="opacity:0.8; margin-bottom:4px;">Window: Raw</div>`;
                    for (const re of rawEntries.slice(0, 5)) {
                        if (re.raw.isTimeout) {
                            content += `<div style="color:#f87171; font-weight:bold;">Raw Timeout</div>`;
                        } else if (typeof re.raw.y === 'number' && Number.isFinite(re.raw.y)) {
                            content += `<div>Latency: ${escapeHTML(formatLatencyMs(re.raw.y))}</div>`;
                        }
                    }
                }

                tooltipEl.innerHTML = content;
            }

            positionExternalTooltip(tooltipEl, context.chart, tooltipModel);
        };
    }

    /**
     * Create external tooltip handler for multi-target charts
     */
    function createMultiTargetExternalTooltipHandler(tooltipEl, multiData, targetsMap) {
        return function (context) {
            const tooltipModel = context.tooltip;
            if (tooltipModel.opacity === 0) {
                tooltipEl.style.display = 'none';
                return;
            }

            if (tooltipModel.dataPoints && tooltipModel.dataPoints.length > 0) {
                const firstPoint = tooltipModel.dataPoints[0];
                const firstData = context.chart.data.datasets[firstPoint.datasetIndex].data[firstPoint.dataIndex];

                let content = '';
                if (firstData && firstData.originalTime) {
                    content += `<div style="font-weight:bold; margin-bottom:4px;">${escapeHTML(new Date(firstData.originalTime).toLocaleString())}</div>`;
                }
                if (firstData && firstData.originalData && firstData.originalData.WindowSeconds !== undefined) {
                    content += `<div style="opacity:0.8; margin-bottom:5px;">Window: ${escapeHTML(formatDurationSeconds(firstData.originalData.WindowSeconds))}</div>`;
                }

                const seenDatasets = new Set();
                for (const dp of tooltipModel.dataPoints) {
                    if (seenDatasets.has(dp.datasetIndex)) continue;
                    seenDatasets.add(dp.datasetIndex);

                    const dsData = context.chart.data.datasets[dp.datasetIndex].data[dp.dataIndex];
                    if (!dsData || !dsData.originalData) continue;
                    const d = dsData.originalData;
                    const tid = dsData.targetId;
                    const tname = (targetsMap && targetsMap[tid]) || context.chart.data.datasets[dp.datasetIndex].label || `Target ${tid}`;
                    const sc = getSeriesColor(dp.datasetIndex);
                    const probes = Number(d.ProbeCount) || 0;
                    const timeouts = Number(d.TimeoutCount) || 0;
                    const lossPct = computeLossPct(probes, timeouts);

                    content += `<div style="font-weight:bold; margin-top:6px; display:flex; align-items:center; gap:6px;">` +
                        `<span style="display:inline-block; width:10px; height:10px; border-radius:2px; background:${sc.hex}; flex-shrink:0;"></span>` +
                        `<span>${escapeHTML(tname)}</span>` +
                        `</div>`;

                    if (probes === 0) {
                        content += `<div style="padding-left:16px; color:#f87171;">Latency: N/A (100% timeout)</div>`;
                    } else {
                        content += `<div style="padding-left:16px;">Max: ${escapeHTML(formatLatencyMs(getBucketP100Ms(d)))}</div>`;
                        content += `<div style="padding-left:16px;">Median: ${escapeHTML(formatLatencyMs((d.P50 || 0) / 1e6))}</div>`;
                        content += `<div style="padding-left:16px;">Min: ${escapeHTML(formatLatencyMs(getBucketP0Ms(d)))}</div>`;
                    }
                    content += `<div style="padding-left:16px;">Success: ${probes} | Timeout: ${timeouts} (${lossPct.toFixed(1)}%)</div>`;
                }

                tooltipEl.innerHTML = content;
            }

            positionExternalTooltip(tooltipEl, context.chart, tooltipModel);
        };
    }

    // ============================================
    // SHARED CHART OPTIONS HELPERS
    // ============================================

    function buildZoomPluginConfig(onZoomComplete) {
        return {
            pan: {
                enabled: true,
                mode: 'x',
                onPanComplete: function ({ chart }) {
                    if (!chart || !chart.scales || !chart.scales.x) return;
                    if (chart._zoomDebounceTimer) {
                        clearTimeout(chart._zoomDebounceTimer);
                        chart._zoomDebounceTimer = null;
                    }
                    if (onZoomComplete) {
                        const { min, max } = chart.scales.x;
                        onZoomComplete(new Date(min), new Date(max));
                    }
                }
            },
            zoom: {
                wheel: {
                    enabled: true,
                    speed: 0.02,
                    modifierKey: 'ctrl'
                },
                drag: {
                    enabled: true,
                    modifierKey: 'shift'
                },
                pinch: {
                    enabled: true
                },
                mode: 'x',
                onZoomComplete: function ({ chart }) {
                    scheduleZoomComplete(chart, onZoomComplete);
                }
            }
        };
    }

    function buildRawDatasets(rawData, { useLogScale, xAxisID }) {
        const result = {
            datasets: [],
            hasRawScatter: false,
            hasRawTimeouts: false
        };

        if (!Array.isArray(rawData) || rawData.length === 0) {
            return result;
        }

        const scatterData = rawData
            .filter(d => d && d.ProbeCount > 0 && d.TimeoutCount === 0 && (!useLogScale || d.MinNS > 0))
            .map(d => ({
                x: new Date(d.Time).getTime(),
                y: d.MinNS / 1e6,
                originalTime: d.Time
            }));

        if (scatterData.length > 0) {
            result.hasRawScatter = true;
            result.datasets.push({
                label: 'Raw Latency (ms)',
                data: scatterData,
                type: 'scatter',
                backgroundColor: RAW_SCATTER_FILL,
                borderColor: RAW_SCATTER_BORDER,
                borderWidth: 1.5,
                pointRadius: 2.5,
                pointHoverRadius: 5,
                xAxisID,
                yAxisID: 'y',
                grouped: false,
                order: 2
            });
        }

        const timeoutData = rawData
            .filter(d => d && (d.TimeoutCount || 0) > 0)
            .map(d => ({
                x: new Date(d.Time).getTime(),
                y: 0.04,
                isTimeout: true,
                originalTime: d.Time
            }));

        if (timeoutData.length > 0) {
            result.hasRawTimeouts = true;
            result.datasets.push({
                label: 'Raw Timeouts',
                data: timeoutData,
                type: 'scatter',
                backgroundColor: TIMEOUT_COLOR_SOLID,
                borderColor: TIMEOUT_COLOR_SOLID,
                borderWidth: 2,
                pointStyle: 'crossRot',
                pointRadius: 5,
                pointHoverRadius: 7,
                xAxisID,
                yAxisID: 'yRawTimeout',
                grouped: false,
                order: 1
            });
        }

        return result;
    }

    // ============================================
    // LEGEND RENDERER
    // ============================================

    /**
     * Render a compact, accessible, theme-aware chart legend into a container element
     */
    function renderChartLegend(el, opts = {}) {
        if (!el) return;
        const {
            mode = 'heatmap',
            multiTarget = false,
            windowSeconds = null,
            yClipped = false,
            maxObservedMs = null,
            showRaw = false,
            rawTruncated = false
        } = opts || {};

        const items = [];

        if (mode === 'heatmap') {
            items.push(
                `<span style="display:inline-flex;align-items:center;gap:6px;">` +
                `<span aria-hidden="true" style="display:inline-block;width:10px;height:14px;border-radius:2px;background:linear-gradient(to bottom,rgba(108,117,125,0.25),rgba(108,117,125,0.9),rgba(108,117,125,0.25));border:1px solid var(--bs-border-color,rgba(128,128,128,0.4));"></span>` +
                `<span>P5–P95 density</span>` +
                `</span>`
            );
            items.push(
                `<span style="display:inline-flex;align-items:center;gap:6px;">` +
                `<span aria-hidden="true" style="display:inline-block;width:14px;height:3px;border-radius:1px;background:var(--bs-body-color,#212529);"></span>` +
                `<span>Median (P50)</span>` +
                `</span>`
            );
            items.push(
                `<span style="display:inline-flex;align-items:center;gap:6px;">` +
                `<span aria-hidden="true" style="display:inline-block;width:12px;height:12px;border-radius:2px;background:rgba(220,53,69,0.32);border-top:3px solid #dc3545;"></span>` +
                `<span>${multiTarget ? 'Timeout shading &amp; per-target top strip' : 'Timeout shading'}</span>` +
                `</span>`
            );
        } else {
            if (multiTarget) {
                items.push(
                    `<span style="display:inline-flex;align-items:center;gap:6px;">` +
                    `<span aria-hidden="true" style="display:inline-block;width:14px;height:2.5px;border-radius:1px;background:#0072B2;"></span>` +
                    `<span>Median (P50) per target</span>` +
                    `</span>`
                );
                items.push(
                    `<span style="display:inline-flex;align-items:center;gap:6px;">` +
                    `<span aria-hidden="true" style="display:inline-block;width:10px;height:10px;border-radius:50%;border:2px solid #dc3545;background:transparent;"></span>` +
                    `<span>Timeouts (hollow marker &amp; top strip)</span>` +
                    `</span>`
                );
            } else {
                items.push(
                    `<span style="display:inline-flex;align-items:center;gap:6px;">` +
                    `<span aria-hidden="true" style="display:inline-block;width:12px;height:2.5px;background:#0072B2;"></span>` +
                    `<span>Median (P50)</span>` +
                    `</span>`
                );
                items.push(
                    `<span style="display:inline-flex;align-items:center;gap:6px;">` +
                    `<span aria-hidden="true" style="display:inline-block;width:12px;height:2px;background:#D55E00;"></span>` +
                    `<span>Max (P100)</span>` +
                    `</span>`
                );
                items.push(
                    `<span style="display:inline-flex;align-items:center;gap:6px;">` +
                    `<span aria-hidden="true" style="display:inline-block;width:12px;height:2px;background:#009E73;"></span>` +
                    `<span>Min (P0)</span>` +
                    `</span>`
                );
                items.push(
                    `<span style="display:inline-flex;align-items:center;gap:6px;">` +
                    `<span aria-hidden="true" style="display:inline-block;width:10px;height:10px;border-radius:2px;background:rgba(220,53,69,0.45);border:1px solid rgba(220,53,69,0.85);"></span>` +
                    `<span>Timeout %</span>` +
                    `</span>`
                );
            }
        }

        if (showRaw) {
            items.push(
                `<span style="display:inline-flex;align-items:center;gap:5px;">` +
                `<span aria-hidden="true" style="display:inline-block;width:8px;height:8px;border-radius:50%;background:${RAW_SCATTER_FILL};border:1.5px solid ${RAW_SCATTER_BORDER};"></span>` +
                `<span>Raw probes</span>` +
                `</span>`
            );
            items.push(
                `<span style="display:inline-flex;align-items:center;gap:5px;">` +
                `<span aria-hidden="true" style="color:${TIMEOUT_COLOR_SOLID};font-weight:700;line-height:1;">&times;</span>` +
                `<span>Raw timeouts</span>` +
                `</span>`
            );
            if (rawTruncated) {
                items.push(
                    `<span style="display:inline-flex;align-items:center;padding:1px 6px;border-radius:999px;font-size:0.75rem;background:rgba(230,159,0,0.18);color:var(--bs-warning-text-emphasis,#997404);border:1px solid rgba(230,159,0,0.45);">` +
                    `Raw display capped at 1,000 points` +
                    `</span>`
                );
            }
        }

        if (windowSeconds !== null && windowSeconds !== undefined && Number.isFinite(Number(windowSeconds))) {
            items.push(
                `<span style="display:inline-flex;align-items:center;padding:1px 7px;border-radius:999px;background:var(--bs-tertiary-bg,rgba(128,128,128,0.12));border:1px solid var(--bs-border-color,rgba(128,128,128,0.28));">` +
                `Bucket: ${escapeHTML(formatDurationSeconds(windowSeconds))}` +
                `</span>`
            );
        }

        if (yClipped) {
            const peakText = (maxObservedMs !== null && maxObservedMs !== undefined && Number.isFinite(Number(maxObservedMs)))
                ? ` (peak ${escapeHTML(formatLatencyMs(maxObservedMs))})`
                : '';
            items.push(
                `<span style="display:inline-flex;align-items:center;gap:4px;padding:1px 7px;border-radius:999px;background:rgba(213,94,0,0.14);color:var(--bs-warning-text-emphasis,#9a3412);border:1px solid rgba(213,94,0,0.4);">` +
                `<span aria-hidden="true">&#9650;</span>` +
                `<span>Y-axis capped${peakText}</span>` +
                `</span>`
            );
        }

        const hint = `<span style="margin-left:auto;opacity:0.85;">Ctrl+scroll or Shift+drag to zoom &middot; Drag to pan</span>`;

        el.setAttribute('role', 'note');
        el.setAttribute('aria-label', 'Chart legend and controls');
        el.innerHTML =
            `<div style="display:flex;flex-wrap:wrap;align-items:center;gap:8px 14px;font-size:0.8rem;line-height:1.35;color:var(--bs-secondary-color,#6c757d);padding:6px 2px 2px;">` +
            items.join('') +
            hint +
            `</div>`;
    }

    // ============================================
    // MAIN CHART RENDERING
    // ============================================

    /**
     * Render a latency chart
     * @param {Object} options
     * @param {HTMLCanvasElement} options.canvas - The canvas element
     * @param {Array} options.data - Array of data objects or array of { targetId, data } for multi-target
     * @param {Object} options.range - { start: Date, end: Date }
     * @param {string} options.mode - 'heatmap' or 'line'
     * @param {boolean} options.useLogScale - Use logarithmic Y-axis
     * @param {boolean} options.uncapY - Disable P95 Y-axis outlier capping
     * @param {Array} options.rawData - Optional raw data for scatter overlay
     * @param {HTMLElement} options.tooltipEl - Optional external tooltip element
     * @param {Object} options.targetsMap - Optional map of targetId to name
     * @param {Function} options.onZoomComplete - Optional callback(start, end) on zoom
     * @param {Function} options.onMetaUpdate - Optional callback(vtMeta) after chart creation
     * @param {Array|Set} options.hiddenLabels - Optional dataset labels to initialize hidden
     * @param {boolean} options.multiTarget - If true, data is array of { targetId, data }
     * @param {boolean} options.animate - Enable chart animation
     * @returns {Chart} The Chart.js instance
     */
    function renderLatencyChart(options) {
        const {
            canvas,
            data,
            range,
            mode = 'heatmap',
            useLogScale = false,
            uncapY = false,
            rawData = [],
            tooltipEl = null,
            targetsMap = {},
            onZoomComplete = null,
            onMetaUpdate = null,
            hiddenLabels = null,
            multiTarget = false,
            animate = true
        } = options || {};

        const ctx = canvas.getContext('2d');
        const safeData = Array.isArray(data) ? data : [];
        const hiddenSet = normalizeHiddenLabels(hiddenLabels);

        let chart;
        if (mode === 'heatmap') {
            chart = renderHeatmapChart(ctx, {
                data: safeData,
                range,
                useLogScale,
                uncapY,
                rawData,
                tooltipEl,
                targetsMap,
                onZoomComplete,
                onMetaUpdate,
                hiddenSet,
                multiTarget,
                animate
            });
        } else {
            chart = renderLineChart(ctx, {
                data: safeData,
                range,
                useLogScale,
                uncapY,
                rawData,
                tooltipEl,
                targetsMap,
                onZoomComplete,
                onMetaUpdate,
                hiddenSet,
                multiTarget,
                animate
            });
        }

        if (chart) {
            activeCharts.add(chart);
        }
        return chart;
    }

    function renderHeatmapChart(chartCtx, options) {
        const {
            data,
            range,
            useLogScale,
            uncapY,
            rawData,
            tooltipEl,
            targetsMap,
            onZoomComplete,
            onMetaUpdate,
            hiddenSet,
            multiTarget,
            animate = true
        } = options;

        const theme = getThemeColors();
        const datasets = [];
        const plugins = [];
        let hasRawAxis = false;
        let hasRawTimeoutAxis = false;

        if (multiTarget) {
            plugins.push(createBarWidthFixPlugin());
            plugins.push(createTimeoutBackgroundPlugin(null, null, { multiTarget: true }));

            for (let i = 0; i < data.length; i++) {
                const entry = data[i] || {};
                const targetId = entry.targetId;
                const targetData = Array.isArray(entry.data) ? entry.data : [];
                const seriesColor = getSeriesColor(i);
                const targetName = (targetsMap && targetsMap[targetId]) || `Target ${targetId}`;

                const barData = transformToBarData(targetData, { targetId, useLogScale });
                const isHidden = hiddenSet.has(targetName) || hiddenSet.has(`${targetName} P50`);

                datasets.push({
                    label: targetName,
                    data: barData,
                    hidden: isHidden,
                    backgroundColor: function (context) {
                        const chart = context.chart;
                        const { ctx, chartArea, scales } = chart;
                        if (!chartArea) return null;

                        const index = context.dataIndex;
                        const d = targetData[index];
                        if (!d || !d.ProbeCount || d.ProbeCount <= 0) return 'rgba(0,0,0,0)';

                        return createHeatmapGradient(ctx, scales, d, {
                            hue: seriesColor.hsl.h,
                            saturation: seriesColor.hsl.s,
                            alpha: 0.72
                        });
                    },
                    borderWidth: 0,
                    barPercentage: 1.0,
                    categoryPercentage: 1.0,
                    xAxisID: 'x',
                    grouped: false,
                    order: 10 - i
                });

                plugins.push(createMedianLinePlugin(targetData, {
                    datasetIndex: i,
                    hue: seriesColor.hsl.h,
                    saturation: seriesColor.hsl.s,
                    pluginId: `medianLine_${i}_${targetId}`
                }));
            }
        } else {
            const barData = transformToBarData(data, { useLogScale });

            datasets.push({
                label: 'Latency Range',
                data: barData,
                hidden: hiddenSet.has('Latency Range'),
                backgroundColor: function (context) {
                    const chart = context.chart;
                    const { ctx, chartArea, scales } = chart;
                    if (!chartArea) return null;

                    const index = context.dataIndex;
                    const d = data[index];
                    if (!d || !d.ProbeCount || d.ProbeCount <= 0) return 'rgba(0,0,0,0)';

                    return createHeatmapGradient(ctx, scales, d);
                },
                borderWidth: 0,
                barPercentage: 1.0,
                categoryPercentage: 1.0,
                xAxisID: 'x',
                grouped: false,
                order: 10
            });

            const rawBuilt = buildRawDatasets(rawData, { useLogScale, xAxisID: 'xRaw' });
            hasRawAxis = rawBuilt.hasRawScatter || rawBuilt.hasRawTimeouts;
            hasRawTimeoutAxis = rawBuilt.hasRawTimeouts;
            for (const rawDs of rawBuilt.datasets) {
                rawDs.hidden = hiddenSet.has(rawDs.label);
                datasets.push(rawDs);
            }

            plugins.push(createBarWidthFixPlugin());
            plugins.push(createTimeoutBackgroundPlugin(data, null, { multiTarget: false }));
            plugins.push(createHoverHighlightPlugin());
            plugins.push(createMedianLinePlugin(data));
        }

        plugins.push(createYClippedIndicatorPlugin(multiTarget));
        plugins.push(createNoDataOverlayPlugin());
        plugins.push(createZoomCleanupPlugin());

        // Calculate Y-axis max and clipping metadata
        const dataArrays = multiTarget ? data.map(d => (d && Array.isArray(d.data) ? d.data : [])) : [data];
        const suggestedYMax = calculateSuggestedYMax(dataArrays);
        const { maxObservedP95, maxObservedP100, maxObserved } = computeObservedYExtents(dataArrays);
        const yClipped = Boolean(!useLogScale && !uncapY && suggestedYMax !== undefined && maxObserved > suggestedYMax);
        const vtMeta = {
            yClipped,
            suggestedYMax,
            maxObserved,
            maxObservedP95,
            maxObservedP100
        };

        const chartOptions = {
            animation: animate ? {} : false,
            responsive: true,
            maintainAspectRatio: false,
            interaction: { mode: 'x', intersect: false },
            scales: {
                x: {
                    type: 'time',
                    time: { displayFormats: TIME_DISPLAY_FORMATS },
                    grid: { display: false, color: theme.grid },
                    border: { color: theme.border },
                    min: range.start.toISOString(),
                    max: range.end.toISOString(),
                    offset: false,
                    ticks: { maxRotation: 45, minRotation: 0, color: theme.text }
                },
                y: {
                    type: useLogScale ? 'logarithmic' : 'linear',
                    display: true,
                    title: { display: true, text: 'Latency (ms)', color: theme.text },
                    grid: { color: theme.grid },
                    border: { color: theme.border },
                    ticks: { color: theme.text },
                    min: useLogScale ? undefined : 0,
                    max: (useLogScale || uncapY) ? undefined : suggestedYMax
                }
            },
            plugins: {
                zoom: buildZoomPluginConfig(onZoomComplete),
                legend: multiTarget ? {
                    display: true,
                    position: 'bottom',
                    labels: {
                        color: theme.text,
                        generateLabels: function (chart) {
                            const currentTheme = getThemeColors();
                            return chart.data.datasets.map((ds, i) => {
                                const sc = getSeriesColor(i);
                                return {
                                    text: ds.label,
                                    fillStyle: sc.hex,
                                    strokeStyle: sc.hex,
                                    fontColor: currentTheme.text,
                                    lineWidth: 1,
                                    hidden: !chart.isDatasetVisible(i),
                                    datasetIndex: i,
                                    index: i
                                };
                            });
                        }
                    }
                } : { display: false }
            }
        };

        if (!multiTarget && hasRawAxis) {
            chartOptions.scales.xRaw = {
                type: 'time',
                display: false,
                min: range.start.toISOString(),
                max: range.end.toISOString(),
                offset: false
            };
        }

        if (!multiTarget && hasRawTimeoutAxis) {
            chartOptions.scales.yRawTimeout = {
                type: 'linear',
                display: false,
                min: 0,
                max: 1
            };
        }

        // Configure tooltip for all 4 heatmap variants
        if (tooltipEl && !multiTarget) {
            chartOptions.plugins.tooltip = {
                enabled: false,
                external: createExternalTooltipHandler(tooltipEl, data)
            };
        } else if (multiTarget && tooltipEl) {
            chartOptions.plugins.tooltip = {
                enabled: false,
                external: createMultiTargetExternalTooltipHandler(tooltipEl, data, targetsMap)
            };
        } else if (multiTarget) {
            chartOptions.plugins.tooltip = {
                backgroundColor: theme.tooltipBg,
                borderColor: theme.tooltipBorder,
                borderWidth: 1,
                titleColor: theme.tooltipText,
                bodyColor: theme.tooltipText,
                callbacks: {
                    title: function (context) {
                        if (context.length > 0 && context[0].raw && context[0].raw.originalTime) {
                            const d = context[0].raw.originalData;
                            const winSuffix = (d && d.WindowSeconds !== undefined)
                                ? ` (Window: ${formatDurationSeconds(d.WindowSeconds)})`
                                : '';
                            return `${new Date(context[0].raw.originalTime).toLocaleString()}${winSuffix}`;
                        }
                        return '';
                    },
                    labelColor: function (context) {
                        const sc = getSeriesColor(context.datasetIndex);
                        return { borderColor: sc.hex, backgroundColor: sc.hex };
                    },
                    label: function (context) {
                        const raw = context.raw;
                        const d = raw && raw.originalData;
                        const tid = raw && raw.targetId;
                        const tname = (targetsMap && targetsMap[tid]) || context.dataset.label || `Target ${tid}`;
                        if (!d) return '';
                        const probes = Number(d.ProbeCount) || 0;
                        const timeouts = Number(d.TimeoutCount) || 0;
                        const lossPct = computeLossPct(probes, timeouts);
                        if (probes === 0) {
                            return [
                                `${tname}: N/A (100% timeout)`,
                                `  Success: 0 | Timeout: ${timeouts} (${lossPct.toFixed(1)}%)`
                            ];
                        }
                        return [
                            `${tname}:`,
                            `  Max: ${formatLatencyMs(getBucketP100Ms(d))}`,
                            `  Median: ${formatLatencyMs((d.P50 || 0) / 1e6)}`,
                            `  Min: ${formatLatencyMs(getBucketP0Ms(d))}`,
                            `  Success: ${probes} | Timeout: ${timeouts} (${lossPct.toFixed(1)}%)`
                        ];
                    }
                }
            };
        } else {
            // Single target without external tooltip (e.g. dashboard.html)
            chartOptions.plugins.tooltip = {
                backgroundColor: theme.tooltipBg,
                borderColor: theme.tooltipBorder,
                borderWidth: 1,
                titleColor: theme.tooltipText,
                bodyColor: theme.tooltipText,
                callbacks: {
                    title: function (context) {
                        if (context.length > 0 && context[0].raw) {
                            const raw = context[0].raw;
                            const ts = raw.originalTime || raw.x;
                            const d = raw.originalData;
                            const winSuffix = (d && d.WindowSeconds !== undefined)
                                ? ` (Window: ${formatDurationSeconds(d.WindowSeconds)})`
                                : '';
                            return ts ? `${new Date(ts).toLocaleString()}${winSuffix}` : '';
                        }
                        return '';
                    },
                    label: function (context) {
                        const raw = context.raw;
                        if (!raw) return '';
                        if (raw.originalData) {
                            const d = raw.originalData;
                            const probes = Number(d.ProbeCount) || 0;
                            const timeouts = Number(d.TimeoutCount) || 0;
                            const lossPct = computeLossPct(probes, timeouts);
                            if (probes === 0) {
                                return `100% Timeout (${timeouts} ${timeouts === 1 ? 'probe' : 'probes'})`;
                            }
                            const p50 = (d.P50 || 0) / 1e6;
                            const p5 = getBucketP5Ms(d);
                            const p95 = getBucketP95Ms(d);
                            const minMs = getBucketP0Ms(d);
                            const maxMs = getBucketP100Ms(d);
                            return [
                                `Median (P50): ${formatLatencyMs(p50)}`,
                                `P5–P95: ${formatLatencyMs(p5)} – ${formatLatencyMs(p95)}`,
                                `Min–Max: ${formatLatencyMs(minMs)} – ${formatLatencyMs(maxMs)}`,
                                `Success: ${probes} | Timeout: ${timeouts} (${lossPct.toFixed(1)}%)`
                            ];
                        }
                        if (raw.isTimeout) {
                            return 'Raw Timeout';
                        }
                        if (typeof raw.y === 'number' && Number.isFinite(raw.y)) {
                            return `${context.dataset.label}: ${formatLatencyMs(raw.y)}`;
                        }
                        return '';
                    }
                }
            };
        }

        const chart = new Chart(chartCtx, {
            type: 'bar',
            data: { datasets },
            options: chartOptions,
            plugins
        });

        chart.$vtMeta = vtMeta;
        if (typeof onMetaUpdate === 'function') {
            onMetaUpdate(vtMeta);
        }

        return chart;
    }

    function renderLineChart(chartCtx, options) {
        const {
            data,
            range,
            useLogScale = false,
            rawData,
            tooltipEl,
            targetsMap,
            onZoomComplete,
            onMetaUpdate,
            hiddenSet,
            multiTarget,
            animate = true
        } = options;

        // Hide any external heatmap tooltip element when switching to line mode
        if (tooltipEl) {
            tooltipEl.style.display = 'none';
        }

        const theme = getThemeColors();
        const datasets = [];
        const plugins = [];
        let hasRawTimeoutAxis = false;

        const linePointRadius = (points, highlightTimeouts) => (context) => {
            const raw = context.raw;
            if (highlightTimeouts && raw && getBucketTimeoutRatio(raw.originalData) >= TIMEOUT_MARKER_MIN_RATIO) {
                return 4;
            }
            if (!points || points.length <= 1) return 3;
            const idx = context.dataIndex;
            const prev = points[idx - 1];
            const next = points[idx + 1];
            if ((!prev || prev.y === null) && (!next || next.y === null)) {
                return 3;
            }
            return 0;
        };

        if (multiTarget) {
            plugins.push(createLineTimeoutPlugin());

            for (let i = 0; i < data.length; i++) {
                const entry = data[i] || {};
                const targetId = entry.targetId;
                const targetData = Array.isArray(entry.data) ? entry.data : [];
                const seriesColor = getSeriesColor(i);
                const targetName = (targetsMap && targetsMap[targetId]) || `Target ${targetId}`;
                const label = `${targetName} P50`;

                const p50Data = targetData.map(d => {
                    const timeMs = new Date(d.Time).getTime();
                    const windowMs = (d.WindowSeconds || 60) * 1000;
                    return {
                        x: timeMs + windowMs / 2,
                        y: toLatencyValue(d.P50, d.ProbeCount, useLogScale),
                        originalTime: d.Time,
                        originalData: d,
                        targetId
                    };
                });

                const isHidden = hiddenSet.has(label) || hiddenSet.has(targetName);

                datasets.push({
                    label,
                    data: p50Data,
                    hidden: isHidden,
                    borderColor: seriesColor.hex,
                    backgroundColor: seriesColor.hex,
                    fill: false,
                    tension: 0.1,
                    borderWidth: 2,
                    yAxisID: 'y',
                    pointRadius: linePointRadius(p50Data, true),
                    pointHitRadius: 10,
                    pointHoverRadius: 5,
                    pointBackgroundColor: function (context) {
                        const raw = context.raw;
                        if (raw && getBucketTimeoutRatio(raw.originalData) >= TIMEOUT_MARKER_MIN_RATIO) {
                            return getThemeColors().pointHollowBg;
                        }
                        return seriesColor.hex;
                    },
                    pointBorderColor: function (context) {
                        const raw = context.raw;
                        if (raw && getBucketTimeoutRatio(raw.originalData) >= TIMEOUT_MARKER_MIN_RATIO) {
                            return TIMEOUT_COLOR_SOLID;
                        }
                        return seriesColor.hex;
                    },
                    pointBorderWidth: function (context) {
                        const raw = context.raw;
                        if (raw && getBucketTimeoutRatio(raw.originalData) >= TIMEOUT_MARKER_MIN_RATIO) {
                            return 2;
                        }
                        return 1;
                    }
                });
            }
        } else {
            // Single target - full line chart aligned to bucket centers matching heatmap
            const p0Data = [];
            const p50Data = [];
            const p100Data = [];
            const timeoutPercentageData = [];

            for (const d of data) {
                const timeMs = new Date(d.Time).getTime();
                const windowMs = (d.WindowSeconds || 60) * 1000;
                const centerX = timeMs + windowMs / 2;
                const probes = Number(d.ProbeCount) || 0;
                const timeouts = Number(d.TimeoutCount) || 0;
                const total = probes + timeouts;

                p0Data.push({
                    x: centerX,
                    y: toLatencyValue(d.P0 ?? d.MinNS, probes, useLogScale),
                    originalTime: d.Time,
                    originalData: d
                });
                p50Data.push({
                    x: centerX,
                    y: toLatencyValue(d.P50, probes, useLogScale),
                    originalTime: d.Time,
                    originalData: d
                });
                p100Data.push({
                    x: centerX,
                    y: toLatencyValue(d.P100 ?? d.MaxNS, probes, useLogScale),
                    originalTime: d.Time,
                    originalData: d
                });
                timeoutPercentageData.push({
                    x: centerX,
                    y: total > 0 ? (timeouts / total) * 100 : 0,
                    originalTime: d.Time,
                    originalData: d
                });
            }

            datasets.push({
                label: 'Timeout %',
                data: timeoutPercentageData,
                hidden: hiddenSet.has('Timeout %'),
                type: 'bar',
                backgroundColor: TIMEOUT_COLOR_FILL,
                borderColor: TIMEOUT_COLOR_BORDER,
                borderWidth: 1,
                yAxisID: 'y1',
                barPercentage: 0.6,
                order: 10
            });
            datasets.push({
                label: 'Max (P100)',
                data: p100Data,
                hidden: hiddenSet.has('Max (P100)'),
                borderColor: '#D55E00',
                backgroundColor: '#D55E00',
                fill: false,
                tension: 0.1,
                borderWidth: 1.5,
                pointRadius: linePointRadius(p100Data, false),
                pointHitRadius: 10,
                pointHoverRadius: 4,
                yAxisID: 'y',
                order: 4
            });
            datasets.push({
                label: 'Median (P50)',
                data: p50Data,
                hidden: hiddenSet.has('Median (P50)'),
                borderColor: '#0072B2',
                backgroundColor: '#0072B2',
                fill: false,
                tension: 0.1,
                borderWidth: 2,
                pointRadius: linePointRadius(p50Data, false),
                pointHitRadius: 10,
                pointHoverRadius: 5,
                yAxisID: 'y',
                order: 3
            });
            datasets.push({
                label: 'Min (P0)',
                data: p0Data,
                hidden: hiddenSet.has('Min (P0)'),
                borderColor: '#009E73',
                backgroundColor: '#009E73',
                fill: false,
                tension: 0.1,
                borderWidth: 1.5,
                pointRadius: linePointRadius(p0Data, false),
                pointHitRadius: 10,
                pointHoverRadius: 4,
                yAxisID: 'y',
                order: 5
            });

            const rawBuilt = buildRawDatasets(rawData, { useLogScale, xAxisID: 'x' });
            hasRawTimeoutAxis = rawBuilt.hasRawTimeouts;
            for (const rawDs of rawBuilt.datasets) {
                rawDs.hidden = hiddenSet.has(rawDs.label);
                datasets.push(rawDs);
            }
        }

        plugins.push(createNoDataOverlayPlugin());
        plugins.push(createZoomCleanupPlugin());

        const dataArrays = multiTarget ? data.map(d => (d && Array.isArray(d.data) ? d.data : [])) : [data];
        const { maxObservedP95, maxObservedP100, maxObserved } = computeObservedYExtents(dataArrays);
        const vtMeta = {
            yClipped: false,
            suggestedYMax: undefined,
            maxObserved,
            maxObservedP95,
            maxObservedP100
        };

        const chartOptions = {
            animation: animate ? {} : false,
            responsive: true,
            maintainAspectRatio: false,
            interaction: { mode: 'nearest', axis: 'x', intersect: false },
            scales: {
                x: {
                    type: 'time',
                    time: { displayFormats: TIME_DISPLAY_FORMATS },
                    grid: { display: false, color: theme.grid },
                    border: { color: theme.border },
                    min: range.start.toISOString(),
                    max: range.end.toISOString(),
                    offset: false,
                    ticks: { maxRotation: 45, minRotation: 0, color: theme.text }
                },
                y: {
                    type: useLogScale ? 'logarithmic' : 'linear',
                    display: true,
                    position: 'left',
                    beginAtZero: !useLogScale,
                    grid: { color: theme.grid },
                    border: { color: theme.border },
                    ticks: { color: theme.text },
                    title: { display: true, text: 'Latency (ms)', color: theme.text }
                }
            },
            plugins: {
                zoom: buildZoomPluginConfig(onZoomComplete),
                legend: {
                    position: 'bottom',
                    labels: { color: theme.text }
                },
                tooltip: {
                    backgroundColor: theme.tooltipBg,
                    borderColor: theme.tooltipBorder,
                    borderWidth: 1,
                    titleColor: theme.tooltipText,
                    bodyColor: theme.tooltipText,
                    callbacks: {
                        title: function (items) {
                            if (!items || items.length === 0) return '';
                            const raw = items[0].raw;
                            const ts = (raw && (raw.originalTime || raw.x)) || items[0].parsed.x;
                            const d = raw && raw.originalData;
                            const winSuffix = (d && d.WindowSeconds !== undefined)
                                ? ` (Window: ${formatDurationSeconds(d.WindowSeconds)})`
                                : '';
                            return ts ? `${new Date(ts).toLocaleString()}${winSuffix}` : '';
                        },
                        label: function (context) {
                            const raw = context.raw;
                            if (multiTarget) {
                                const d = raw && raw.originalData;
                                const tid = raw && raw.targetId;
                                const tname = (targetsMap && targetsMap[tid]) || context.dataset.label || `Target ${tid}`;
                                if (!d) {
                                    return `${tname}: ${formatLatencyMs(context.parsed.y)}`;
                                }
                                const probes = Number(d.ProbeCount) || 0;
                                const timeouts = Number(d.TimeoutCount) || 0;
                                const lossPct = computeLossPct(probes, timeouts);
                                if (probes === 0) {
                                    return [
                                        `${tname}: N/A (100% timeout)`,
                                        `  Success: 0 | Timeout: ${timeouts} (${lossPct.toFixed(1)}%)`
                                    ];
                                }
                                return [
                                    `${tname}: ${formatLatencyMs(context.parsed.y)} (Median)`,
                                    `  Min: ${formatLatencyMs(getBucketP0Ms(d))} | Max: ${formatLatencyMs(getBucketP100Ms(d))}`,
                                    `  Success: ${probes} | Timeout: ${timeouts} (${lossPct.toFixed(1)}%)`
                                ];
                            }

                            // Single-target line chart
                            if (context.dataset.yAxisID === 'y1') {
                                const d = raw && raw.originalData;
                                if (d) {
                                    const probes = Number(d.ProbeCount) || 0;
                                    const timeouts = Number(d.TimeoutCount) || 0;
                                    const total = probes + timeouts;
                                    const pct = computeLossPct(probes, timeouts);
                                    return `Timeout: ${timeouts} / ${total} (${pct.toFixed(1)}%)`;
                                }
                                return `Timeout: ${Number(context.parsed.y || 0).toFixed(1)}%`;
                            }
                            if (raw && raw.isTimeout) {
                                return 'Raw Timeout';
                            }
                            return `${context.dataset.label}: ${formatLatencyMs(context.parsed.y)}`;
                        },
                        afterBody: function (items) {
                            if (!items || items.length === 0) return [];
                            const lines = [];
                            if (multiTarget) {
                                const firstRaw = items[0].raw;
                                const hoveredTime = firstRaw && firstRaw.originalTime;
                                if (!hoveredTime) return [];
                                const hoveredMs = new Date(hoveredTime).getTime();
                                const shownDs = new Set(items.map(it => it.datasetIndex));
                                const chart = items[0].chart;
                                chart.data.datasets.forEach((ds, dsIdx) => {
                                    if (shownDs.has(dsIdx) || !chart.isDatasetVisible(dsIdx)) return;
                                    const match = (ds.data || []).find(pt => pt && pt.originalTime && new Date(pt.originalTime).getTime() === hoveredMs);
                                    if (!match || !match.originalData) return;
                                    const d = match.originalData;
                                    if ((d.ProbeCount || 0) === 0 && (d.TimeoutCount || 0) > 0) {
                                        const tid = match.targetId;
                                        const tname = (targetsMap && targetsMap[tid]) || ds.label || `Target ${tid}`;
                                        lines.push(`${tname}: N/A (100% timeout — ${d.TimeoutCount} timeouts)`);
                                    }
                                });
                            } else {
                                const raw = items[0].raw;
                                const d = raw && raw.originalData;
                                if (d && (d.ProbeCount || 0) === 0 && (d.TimeoutCount || 0) > 0) {
                                    lines.push('Latency: N/A (100% timeout)');
                                }
                            }
                            return lines;
                        }
                    }
                }
            }
        };

        // Add Y1 axis for timeout percentage (single target only)
        if (!multiTarget) {
            chartOptions.scales.y1 = {
                type: 'linear',
                display: true,
                position: 'right',
                beginAtZero: true,
                min: 0,
                max: 100,
                title: { display: true, text: 'Timeout (%)', color: theme.text },
                ticks: { color: theme.text },
                border: { color: theme.border },
                grid: { drawOnChartArea: false }
            };
        }

        if (!multiTarget && hasRawTimeoutAxis) {
            chartOptions.scales.yRawTimeout = {
                type: 'linear',
                display: false,
                min: 0,
                max: 1
            };
        }

        const chart = new Chart(chartCtx, {
            type: 'line',
            data: { datasets },
            options: chartOptions,
            plugins
        });

        chart.$vtMeta = vtMeta;
        if (typeof onMetaUpdate === 'function') {
            onMetaUpdate(vtMeta);
        }

        return chart;
    }

    // ============================================
    // PUBLIC API
    // ============================================

    return {
        PALETTE,
        getSeriesColor,
        escapeHTML,
        toLocalISO,
        TIME_DISPLAY_FORMATS,
        formatDurationSeconds,
        formatLatencyMs,
        computeSummaryStats,
        getHiddenLabels,
        renderChartLegend,
        calculateSuggestedYMax,
        transformToBarData,
        createTimeoutBackgroundPlugin,
        createLineTimeoutPlugin,
        createMedianLinePlugin,
        createHoverHighlightPlugin,
        createBarWidthFixPlugin,
        createNoDataOverlayPlugin,
        createHeatmapGradient,
        createExternalTooltipHandler,
        createMultiTargetExternalTooltipHandler,
        renderLatencyChart,
        getTimeParamsFromURL,
        updateURLTimeParams
    };
})();
