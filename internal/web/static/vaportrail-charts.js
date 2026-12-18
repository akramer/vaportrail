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
    // TIME UTILITIES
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
     * Uses pushState to avoid page reload
     */
    function updateURLTimeParams(start, end) {
        if (!start || !end) return;
        const url = new URL(window.location);
        url.searchParams.set('start', start.toISOString());
        url.searchParams.set('end', end.toISOString());
        window.history.pushState({}, '', url);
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
     * Plugin to cancel pending per-chart zoom debounce timer on chart destroy
     */
    function createZoomCleanupPlugin() {
        return {
            id: 'zoomDebounceCleanup',
            beforeDestroy: (chart) => {
                if (chart._zoomDebounceTimer) {
                    clearTimeout(chart._zoomDebounceTimer);
                    chart._zoomDebounceTimer = null;
                }
            }
        };
    }

    // ============================================
    // DATA PROCESSING
    // ============================================

    /**
     * Calculate suggested Y-axis max from P95 values
     * Uses 95th percentile of P95 values with 10% headroom
     */
    function calculateSuggestedYMax(dataArray) {
        const allP95Values = [];
        for (const data of dataArray) {
            for (const d of data) {
                if (d.Percentiles && d.Percentiles.length === 21) {
                    const val = d.Percentiles[19] / 1e6;
                    if (val > 0) allP95Values.push(val);
                }
            }
        }
        if (allP95Values.length === 0) return undefined;
        allP95Values.sort((a, b) => a - b);
        return allP95Values[Math.floor(allP95Values.length * 0.95)] * 1.1;
    }

    /**
     * Transform API data to bar chart data format
     */
    function transformToBarData(data, options = {}) {
        return data.map(d => {
            const timeMs = new Date(d.Time).getTime();
            const windowMs = (d.WindowSeconds || 60) * 1000;
            // Percentiles array: index 0=P0, 1=P5, 2=P10, ... 19=P95, 20=P100 (in nanoseconds)
            const p5 = d.Percentiles && d.Percentiles.length === 21 ? d.Percentiles[1] : (d.P0 || d.MinNS);
            const p95 = d.Percentiles && d.Percentiles.length === 21 ? d.Percentiles[19] : (d.P100 || d.MaxNS);
            return {
                x: timeMs + windowMs / 2, // Shift right by half window to align start
                y: [p5 / 1000000, p95 / 1000000],
                originalTime: d.Time,
                originalData: d,  // Full original data for bar width calculation
                targetId: options.targetId
            };
        });
    }

    // ============================================
    // CHART PLUGINS
    // ============================================

    /**
     * Create timeout background plugin - draws red backgrounds based on timeout percentage
     */
    function createTimeoutBackgroundPlugin(data = null, datasetIndex = null) {
        return {
            id: 'customCanvasBackgroundColor',
            beforeDatasetsDraw: (chart) => {
                const { ctx, chartArea, scales } = chart;
                if (!chartArea || !scales || !scales.x) return;
                const xScale = scales.x;

                ctx.save();
                ctx.beginPath();
                ctx.rect(chartArea.left, chartArea.top, chartArea.right - chartArea.left, chartArea.bottom - chartArea.top);
                ctx.clip();

                const drawDatasetTimeouts = (dsIndex, dsData) => {
                    if (!chart.isDatasetVisible(dsIndex)) return;
                    const meta = chart.getDatasetMeta(dsIndex);
                    if (!meta || meta.hidden || meta.type !== 'bar') return;
                    const dataset = chart.data.datasets[dsIndex];

                    meta.data.forEach((bar, i) => {
                        const point = dataset && dataset.data ? dataset.data[i] : null;
                        const d = (point && point.originalData) || (dsData ? dsData[i] : null);
                        if (!d) return;

                        const total = (d.ProbeCount || 0) + (d.TimeoutCount || 0);
                        if (total === 0 || !d.TimeoutCount) return;
                        const timeoutPct = Math.max(0, Math.min(1, d.TimeoutCount / total));

                        let width = bar.width;
                        let x = bar.x - width / 2;
                        if (point && point.originalData && Number.isFinite(point.x)) {
                            const windowMs = (point.originalData.WindowSeconds || 60) * 1000;
                            const startPixel = xScale.getPixelForValue(point.x - windowMs / 2);
                            const endPixel = xScale.getPixelForValue(point.x + windowMs / 2);
                            const computedWidth = Math.abs(endPixel - startPixel);
                            if (Number.isFinite(computedWidth) && computedWidth > 0) {
                                width = computedWidth;
                                x = Math.min(startPixel, endPixel);
                            }
                        }
                        if (!Number.isFinite(x) || !Number.isFinite(width) || width <= 0) return;

                        ctx.fillStyle = `rgba(255, 0, 0, ${timeoutPct})`;
                        ctx.fillRect(x, chartArea.top, width, chartArea.bottom - chartArea.top);
                    });
                };

                if (datasetIndex !== null && datasetIndex !== undefined) {
                    drawDatasetTimeouts(datasetIndex, data);
                } else {
                    chart.data.datasets.forEach((_, dsIndex) => {
                        drawDatasetTimeouts(dsIndex, dsIndex === 0 ? data : null);
                    });
                }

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
        const pluginId = options.pluginId || 'medianLine';

        return {
            id: pluginId,
            afterDatasetsDraw: (chart) => {
                const meta = chart.getDatasetMeta(datasetIndex);
                if (!meta || meta.hidden || !chart.isDatasetVisible(datasetIndex)) return;

                const { ctx, scales, chartArea } = chart;
                if (!chartArea) return;

                ctx.save();
                ctx.beginPath();
                ctx.rect(chartArea.left, chartArea.top, chartArea.right - chartArea.left, chartArea.bottom - chartArea.top);
                ctx.clip();

                if (hue !== undefined) {
                    ctx.strokeStyle = `hsla(${hue}, 100%, 30%, 0.9)`;
                } else {
                    ctx.strokeStyle = 'rgba(0, 0, 0, 0.9)';
                }
                ctx.lineWidth = 3;

                data.forEach((d, idx) => {
                    if (!d || d.ProbeCount === 0) return;
                    const bar = meta.data[idx];
                    if (!bar) return;

                    const medianVal = (d.P50 || 0) / 1000000;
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
     * Create hover highlight plugin - green tint on hovered column
     */
    function createHoverHighlightPlugin() {
        return {
            id: 'hoverHighlight',
            afterDatasetsDraw: (chart) => {
                const activeElements = chart.getActiveElements();
                if (activeElements.length > 0) {
                    const { ctx, chartArea } = chart;
                    if (!chartArea) return;
                    const activePoint = activeElements[0];
                    const x = activePoint.element.x;
                    const width = activePoint.element.width;
                    if (!Number.isFinite(x) || !Number.isFinite(width) || width <= 0) return;

                    ctx.save();
                    ctx.beginPath();
                    ctx.rect(chartArea.left, chartArea.top, chartArea.right - chartArea.left, chartArea.bottom - chartArea.top);
                    ctx.clip();
                    ctx.fillStyle = 'rgba(0, 255, 0, 0.2)';
                    ctx.fillRect(x - width / 2, chartArea.top, width, chartArea.bottom - chartArea.top);
                    ctx.restore();
                }
            }
        };
    }

    /**
     * Create bar width fix plugin - ensures bars have exact pixel widths based on time window
     * This prevents gaps when zoomed in and overlap when zoomed out
     */
    function createBarWidthFixPlugin() {
        return {
            id: 'barWidthFix',
            beforeDatasetsDraw: (chart) => {
                const xScale = chart.scales.x;
                if (!xScale) return;

                chart.data.datasets.forEach((dataset, datasetIndex) => {
                    if (chart.config.type !== 'bar') return;
                    const meta = chart.getDatasetMeta(datasetIndex);
                    if (meta.type !== 'bar') return;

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

                        // Set the exact width on the bar element
                        bar.width = exactWidth;
                    });
                });
            }
        };
    }

    // ============================================
    // GRADIENT BUILDERS
    // ============================================

    /**
     * Create heatmap gradient for a bar
     * @param {CanvasRenderingContext2D} ctx - Canvas context
     * @param {Object} scales - Chart scales
     * @param {Object} d - Data point with Percentiles array
     * @param {Object} options - { hue: number (optional), alpha: number (optional) }
     */
    function createHeatmapGradient(ctx, scales, d, options = {}) {
        const hue = options.hue;
        const alpha = options.alpha || 1.0;

        if (!d.Percentiles || d.Percentiles.length !== 21) {
            // Fallback for missing percentiles
            if (hue !== undefined) {
                return `hsla(${hue}, 85%, 45%, ${alpha})`;
            }
            return 'black';
        }

        const pValues = d.Percentiles.map(v => v / 1000000);
        const p5Val = pValues[1];
        const p95Val = pValues[19];
        const topY = scales.y.getPixelForValue(p95Val);
        const bottomY = scales.y.getPixelForValue(p5Val);

        if (!Number.isFinite(topY) || !Number.isFinite(bottomY) || Math.abs(topY - bottomY) < 0.1) {
            if (hue !== undefined) {
                return `hsla(${hue}, 90%, 40%, ${alpha})`;
            }
            return 'rgba(0,0,0,1)';
        }

        const gradient = ctx.createLinearGradient(0, topY, 0, bottomY);

        // Build gradient stops
        let stops = [];
        for (let i = 1; i <= 19; i++) {
            const val = pValues[i];
            const y = scales.y.getPixelForValue(val);
            if (!Number.isFinite(y)) continue;
            let stop = (y - topY) / (bottomY - topY);
            if (!Number.isFinite(stop)) continue;
            stop = Math.max(0, Math.min(1, stop));

            // Distance from median (i=10) with exponential falloff
            const dist = Math.abs(i - 10) / 9;
            const curve = Math.pow(dist, 0.7);
            const lightness = 25 + curve * 65; // 25% (dark) to 90% (light)
            const stopAlpha = alpha * (1 - curve * 0.5);
            stops.push({ stop, lightness, alpha: stopAlpha });
        }

        // Sort and deduplicate stops
        stops.sort((a, b) => a.stop - b.stop);
        let uniqueStops = [];
        if (stops.length > 0) {
            let current = stops[0];
            for (let k = 1; k < stops.length; k++) {
                const next = stops[k];
                if (Math.abs(next.stop - current.stop) < 1e-5) {
                    if (next.lightness < current.lightness) {
                        current = next;
                    }
                } else {
                    uniqueStops.push(current);
                    current = next;
                }
            }
            uniqueStops.push(current);
        }

        // Add color stops
        if (uniqueStops.length === 0) {
            if (hue !== undefined) {
                return `hsla(${hue}, 90%, 40%, ${alpha})`;
            }
            return 'rgba(0,0,0,1)';
        }
        uniqueStops.forEach(s => {
            if (hue !== undefined) {
                gradient.addColorStop(s.stop, `hsla(${hue}, 85%, ${s.lightness}%, ${s.alpha})`);
            } else {
                const gray = Math.floor(255 * (s.lightness / 100));
                gradient.addColorStop(s.stop, `rgba(${gray}, ${gray}, ${gray}, ${s.alpha})`);
            }
        });

        return gradient;
    }

    // ============================================
    // EXTERNAL TOOLTIP
    // ============================================

    /**
     * Create external tooltip handler for detailed percentile display
     */
    function createExternalTooltipHandler(tooltipEl, data) {
        return function (context) {
            const tooltipModel = context.tooltip;
            if (tooltipModel.opacity === 0) {
                tooltipEl.style.display = 'none';
                return;
            }

            // Build tooltip content BEFORE measuring tooltipEl.offsetWidth
            if (tooltipModel.body && tooltipModel.dataPoints && tooltipModel.dataPoints.length > 0) {
                const item = tooltipModel.dataPoints[0];
                const barData = context.chart.data.datasets[item.datasetIndex].data[item.dataIndex];

                if (!barData) {
                    tooltipEl.style.display = 'none';
                    return;
                }

                let content = '';
                if (barData.originalData) {
                    const originalData = barData.originalData;
                    if (barData.originalTime) {
                        content += `<div style="font-weight:bold; margin-bottom:5px;">${new Date(barData.originalTime).toLocaleString()}</div>`;
                    }

                    if (originalData.Percentiles && originalData.Percentiles.length === 21) {
                        for (let k = 10; k >= 0; k--) {
                            const p = k * 10;
                            const idx = k * 2;
                            const val = originalData.Percentiles[idx] / 1e6;
                            content += `<div>P${p}: ${val.toFixed(2)} ms</div>`;
                        }
                    } else {
                        content += `<div>Max: ${(originalData.P100 / 1e6).toFixed(2)} ms</div>`;
                        content += `<div>Median: ${(originalData.P50 / 1e6).toFixed(2)} ms</div>`;
                        content += `<div>Min: ${(originalData.P0 / 1e6).toFixed(2)} ms</div>`;
                    }
                    content += `<hr style="border: 0; border-top: 1px solid #555; margin: 5px 0;">`;
                    content += `<div>Success: ${originalData.ProbeCount}</div>`;
                    content += `<div>Timeout: ${originalData.TimeoutCount}</div>`;
                } else {
                    // Raw scatter point
                    if (barData.x !== undefined) {
                        content += `<div style="font-weight:bold; margin-bottom:5px;">${new Date(barData.x).toLocaleString()}</div>`;
                    }
                    if (typeof barData.y === 'number' && Number.isFinite(barData.y)) {
                        content += `<div>Latency: ${barData.y.toFixed(2)} ms</div>`;
                    }
                }

                tooltipEl.innerHTML = content;
            }

            // Reveal hidden to measure actual offsetWidth on first hover
            tooltipEl.style.visibility = 'hidden';
            tooltipEl.style.display = 'block';

            // Smart relative positioning (5% offset, prefer left)
            const offset = context.chart.width * 0.05;
            const tooltipWidth = tooltipEl.offsetWidth;
            const chartLeft = context.chart.chartArea.left;
            const caretX = tooltipModel.caretX;

            let targetLeft = caretX - offset - tooltipWidth;

            if (targetLeft < chartLeft) {
                tooltipEl.style.left = (caretX + offset) + 'px';
                tooltipEl.style.right = 'auto';
            } else {
                tooltipEl.style.left = targetLeft + 'px';
                tooltipEl.style.right = 'auto';
            }

            tooltipEl.style.visibility = 'visible';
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

            // Build tooltip content BEFORE measuring tooltipEl.offsetWidth
            if (tooltipModel.body && tooltipModel.dataPoints && tooltipModel.dataPoints.length > 0) {
                const firstPoint = tooltipModel.dataPoints[0];
                const barData = context.chart.data.datasets[firstPoint.datasetIndex].data[firstPoint.dataIndex];

                let content = '';
                if (barData && barData.originalTime) {
                    content += `<div style="font-weight:bold; margin-bottom:5px;">${new Date(barData.originalTime).toLocaleString()}</div>`;
                }

                for (const dp of tooltipModel.dataPoints) {
                    const dsData = context.chart.data.datasets[dp.datasetIndex].data[dp.dataIndex];
                    if (!dsData || !dsData.originalData) continue;
                    const d = dsData.originalData;
                    const tid = dsData.targetId;
                    const tname = targetsMap[tid] || `Target ${tid}`;

                    content += `<div style="font-weight:bold; margin-top:5px;">${escapeHTML(tname)}</div>`;
                    content += `<div>  Max: ${(d.P100 / 1e6).toFixed(2)} ms</div>`;
                    content += `<div>  Median: ${(d.P50 / 1e6).toFixed(2)} ms</div>`;
                    content += `<div>  Min: ${(d.P0 / 1e6).toFixed(2)} ms</div>`;
                    content += `<div>  Success: ${d.ProbeCount} | Timeout: ${d.TimeoutCount}</div>`;
                }

                tooltipEl.innerHTML = content;
            }

            // Reveal hidden to measure actual offsetWidth on first hover
            tooltipEl.style.visibility = 'hidden';
            tooltipEl.style.display = 'block';

            // Smart relative positioning (5% offset, prefer left)
            const offset = context.chart.width * 0.05;
            const tooltipWidth = tooltipEl.offsetWidth;
            const chartLeft = context.chart.chartArea.left;
            const caretX = tooltipModel.caretX;

            let targetLeft = caretX - offset - tooltipWidth;

            if (targetLeft < chartLeft) {
                tooltipEl.style.left = (caretX + offset) + 'px';
                tooltipEl.style.right = 'auto';
            } else {
                tooltipEl.style.left = targetLeft + 'px';
                tooltipEl.style.right = 'auto';
            }

            tooltipEl.style.visibility = 'visible';
        };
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
     * @param {Array} options.rawData - Optional raw data for scatter overlay
     * @param {HTMLElement} options.tooltipEl - Optional external tooltip element
     * @param {Object} options.targetsMap - Optional map of targetId to name
     * @param {Function} options.onZoomComplete - Optional callback(start, end) on zoom
     * @param {boolean} options.multiTarget - If true, data is array of { targetId, data }
     * @returns {Chart} The Chart.js instance
     */
    function renderLatencyChart(options) {
        const {
            canvas,
            data,
            range,
            mode = 'heatmap',
            useLogScale = false,
            rawData = [],
            tooltipEl = null,
            targetsMap = {},
            onZoomComplete = null,
            multiTarget = false,
            animate = true
        } = options;

        const ctx = canvas.getContext('2d');

        if (mode === 'heatmap') {
            return renderHeatmapChart(ctx, {
                data,
                range,
                useLogScale,
                rawData,
                tooltipEl,
                targetsMap,
                onZoomComplete,
                multiTarget,
                animate
            });
        } else {
            return renderLineChart(ctx, {
                data,
                range,
                useLogScale,
                rawData,
                targetsMap,
                onZoomComplete,
                multiTarget,
                animate
            });
        }
    }

    function renderHeatmapChart(chartCtx, options) {
        const {
            data,
            range,
            useLogScale,
            rawData,
            tooltipEl,
            targetsMap,
            onZoomComplete,
            multiTarget,
            animate = true
        } = options;

        const datasets = [];
        const plugins = [];

        if (multiTarget) {
            // Run barWidthFix before timeout background so widths are always exact
            plugins.push(createBarWidthFixPlugin());
            plugins.push(createTimeoutBackgroundPlugin());

            // Multi-target mode (dashboard view)
            for (let i = 0; i < data.length; i++) {
                const { targetId, data: targetData } = data[i];
                const hue = (i * 137) % 360;
                const targetName = targetsMap[targetId] || `Target ${targetId}`;

                const barData = transformToBarData(targetData, { targetId });

                datasets.push({
                    label: targetName,
                    data: barData,
                    backgroundColor: function (context) {
                        const chart = context.chart;
                        const { ctx, chartArea, scales } = chart;
                        if (!chartArea) return null;

                        const index = context.dataIndex;
                        const d = targetData[index];
                        if (!d || d.ProbeCount === 0) return 'rgba(0,0,0,0)';

                        return createHeatmapGradient(ctx, scales, d, { hue, alpha: 0.7 });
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
                    hue,
                    pluginId: `medianLine_${i}_${targetId}`
                }));
            }
        } else {
            // Single-target mode
            const barData = transformToBarData(data);

            datasets.push({
                label: 'Latency Range',
                data: barData,
                backgroundColor: function (context) {
                    const chart = context.chart;
                    const { ctx, chartArea, scales } = chart;
                    if (!chartArea) return null;

                    const index = context.dataIndex;
                    const d = data[index];
                    if (!d || d.ProbeCount === 0) return 'rgba(0,0,0,0)';

                    return createHeatmapGradient(ctx, scales, d);
                },
                borderWidth: 0,
                barPercentage: 1.0,
                categoryPercentage: 1.0,
                xAxisID: 'x',
                grouped: false,
                order: 10
            });

            // Add raw data scatter if available
            if (rawData && rawData.length > 0) {
                const scatterData = rawData
                    .filter(d => d.ProbeCount > 0 && d.TimeoutCount === 0)
                    .map(d => ({ x: d.Time, y: d.MinNS / 1000000 }));
                if (scatterData.length > 0) {
                    datasets.push({
                        label: 'Raw Latency (ms)',
                        data: scatterData,
                        type: 'scatter',
                        backgroundColor: '#00ffff',
                        borderColor: '#00ffff',
                        borderWidth: 2,
                        pointRadius: 2,
                        xAxisID: 'xRaw',
                        grouped: false,
                        order: 1
                    });
                }
            }

            // Run barWidthFix before timeout background so widths are always exact
            plugins.push(createBarWidthFixPlugin());
            plugins.push(createTimeoutBackgroundPlugin(data));
            plugins.push(createHoverHighlightPlugin());
            plugins.push(createMedianLinePlugin(data));
        }

        plugins.push(createZoomCleanupPlugin());

        // Calculate Y-axis max
        const dataArrays = multiTarget ? data.map(d => d.data) : [data];
        const suggestedYMax = calculateSuggestedYMax(dataArrays);

        // Build chart options
        const chartOptions = {
            animation: animate ? {} : false,
            responsive: true,
            maintainAspectRatio: false,
            interaction: { mode: multiTarget ? 'x' : 'index', intersect: false },
            scales: {
                x: {
                    type: 'time',
                    time: { displayFormats: TIME_DISPLAY_FORMATS },
                    grid: { display: false },
                    min: range.start.toISOString(),
                    max: range.end.toISOString(),
                    offset: false,
                    ticks: { maxRotation: 45, minRotation: 0 }
                },
                y: {
                    type: useLogScale ? 'logarithmic' : 'linear',
                    display: true,
                    title: { display: true, text: 'Latency (ms)' },
                    min: useLogScale ? undefined : 0,
                    max: useLogScale ? undefined : suggestedYMax
                }
            },
            plugins: {
                zoom: {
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
                            speed: 0.02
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
                            // Debounce zoom callback per chart instance
                            scheduleZoomComplete(chart, onZoomComplete);
                        }
                    }
                },
                legend: multiTarget ? {
                    display: true,
                    position: 'bottom',
                    labels: {
                        generateLabels: function (chart) {
                            return chart.data.datasets.map((ds, i) => ({
                                text: ds.label,
                                fillStyle: `hsla(${(i * 137) % 360}, 80%, 50%, 0.8)`,
                                strokeStyle: `hsla(${(i * 137) % 360}, 80%, 40%, 1)`,
                                lineWidth: 1,
                                hidden: !chart.isDatasetVisible(i),
                                datasetIndex: i,
                                index: i
                            }));
                        }
                    }
                } : { display: false }
            }
        };

        // Add xRaw axis if raw data exists
        if (!multiTarget && rawData && rawData.some(d => d.ProbeCount > 0 && d.TimeoutCount === 0)) {
            chartOptions.scales.xRaw = {
                type: 'time',
                display: false,
                min: range.start.toISOString(),
                max: range.end.toISOString(),
                offset: false
            };
        }

        // Add tooltip configuration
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
                callbacks: {
                    title: function (context) {
                        // Use originalTime (window start) instead of centered x value
                        if (context.length > 0 && context[0].raw.originalTime) {
                            return new Date(context[0].raw.originalTime).toLocaleString();
                        }
                        return '';
                    },
                    label: function (context) {
                        const d = context.raw.originalData;
                        const tid = context.raw.targetId;
                        const tname = targetsMap[tid] || `Target ${tid}`;
                        if (!d) return '';
                        return [
                            `${tname}:`,
                            `  Max: ${(d.P100 / 1e6).toFixed(2)} ms`,
                            `  Median: ${(d.P50 / 1e6).toFixed(2)} ms`,
                            `  Min: ${(d.P0 / 1e6).toFixed(2)} ms`,
                            `  Success: ${d.ProbeCount}`,
                            `  Timeout: ${d.TimeoutCount}`
                        ];
                    }
                }
            };
        } else {
            // Single target without external tooltip (dashboard.html)
            // Add title callback to show correct time
            chartOptions.plugins.tooltip = {
                callbacks: {
                    title: function (context) {
                        if (context.length > 0 && context[0].raw && context[0].raw.originalTime) {
                            return new Date(context[0].raw.originalTime).toLocaleString();
                        }
                        return '';
                    }
                }
            };
        }

        return new Chart(chartCtx, {
            type: 'bar',
            data: { datasets },
            options: chartOptions,
            plugins
        });
    }

    function renderLineChart(chartCtx, options) {
        const {
            data,
            range,
            useLogScale = false,
            rawData,
            targetsMap,
            onZoomComplete,
            multiTarget,
            animate = true
        } = options;

        const datasets = [];
        const plugins = [createZoomCleanupPlugin()];

        if (multiTarget) {
            const colors = ['#FF0000', '#00FF00', '#0000FF', '#FF00FF', '#00FFFF', '#FFFF00'];
            for (let i = 0; i < data.length; i++) {
                const { targetId, data: targetData } = data[i];
                const color = colors[i % colors.length];
                const targetName = targetsMap[targetId] || `Target ${targetId}`;

                const p50Data = targetData.map(d => ({
                    x: d.Time,
                    y: d.ProbeCount === 0 ? null : (d.P50) / 1000000
                }));

                datasets.push({
                    label: `${targetName} P50`,
                    data: p50Data,
                    borderColor: color,
                    backgroundColor: color,
                    fill: false,
                    tension: 0.1,
                    borderWidth: 2,
                    yAxisID: 'y'
                });
            }
        } else {
            // Single target - full line chart
            const p0Data = data.map(d => ({
                x: d.Time,
                y: d.ProbeCount === 0 ? null : (d.P0 || d.MinNS) / 1000000
            }));
            const p50Data = data.map(d => ({
                x: d.Time,
                y: d.ProbeCount === 0 ? null : (d.P50) / 1000000
            }));
            const p100Data = data.map(d => ({
                x: d.Time,
                y: d.ProbeCount === 0 ? null : (d.P100 || d.MaxNS) / 1000000
            }));
            const timeoutPercentageData = data.map(d => {
                const total = d.ProbeCount + d.TimeoutCount;
                return { x: d.Time, y: total > 0 ? (d.TimeoutCount / total) * 100 : 0 };
            });

            datasets.push({
                label: 'Timeout %',
                data: timeoutPercentageData,
                type: 'bar',
                backgroundColor: 'rgba(255, 99, 132, 0.5)',
                borderColor: 'rgba(255, 99, 132, 1)',
                borderWidth: 1,
                yAxisID: 'y1',
                barPercentage: 0.5
            });
            datasets.push({ label: 'Max (P100)', data: p100Data, borderColor: '#FF0000', backgroundColor: '#FF0000', fill: false, tension: 0.1, borderWidth: 1, yAxisID: 'y' });
            datasets.push({ label: 'Median (P50)', data: p50Data, borderColor: '#00FF00', backgroundColor: '#00FF00', fill: false, tension: 0.1, borderWidth: 2, yAxisID: 'y' });
            datasets.push({ label: 'Min (P0)', data: p0Data, borderColor: '#4B0082', backgroundColor: '#4B0082', fill: false, tension: 0.1, borderWidth: 1, yAxisID: 'y' });

            if (rawData && rawData.length > 0) {
                const scatterData = rawData
                    .filter(d => d.ProbeCount > 0 && d.TimeoutCount === 0)
                    .map(d => ({ x: d.Time, y: d.MinNS / 1000000 }));
                if (scatterData.length > 0) {
                    datasets.push({
                        label: 'Raw Latency (ms)',
                        data: scatterData,
                        type: 'scatter',
                        backgroundColor: 'black',
                        borderColor: 'black',
                        borderWidth: 2,
                        pointRadius: 2,
                        yAxisID: 'y'
                    });
                }
            }
        }

        const chartOptions = {
            animation: animate ? {} : false,
            responsive: true,
            maintainAspectRatio: false,
            interaction: { mode: multiTarget ? 'x' : 'index', intersect: false },
            scales: {
                x: {
                    type: 'time',
                    time: { displayFormats: TIME_DISPLAY_FORMATS },
                    grid: { display: false },
                    min: range.start.toISOString(),
                    max: range.end.toISOString(),
                    ticks: { maxRotation: 45, minRotation: 0 }
                },
                y: {
                    type: useLogScale ? 'logarithmic' : 'linear',
                    display: true,
                    position: 'left',
                    beginAtZero: !useLogScale,
                    title: { display: true, text: 'Latency (ms)' }
                }
            },
            plugins: {
                zoom: {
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
                            speed: 0.02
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
                            // Debounce zoom callback per chart instance
                            scheduleZoomComplete(chart, onZoomComplete);
                        }
                    }
                },
                legend: { position: 'bottom' }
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
                grid: { drawOnChartArea: false }
            };
        }

        return new Chart(chartCtx, {
            type: 'line',
            data: { datasets },
            options: chartOptions,
            plugins
        });
    }

    // ============================================
    // PUBLIC API
    // ============================================

    return {
        escapeHTML,
        toLocalISO,
        TIME_DISPLAY_FORMATS,
        calculateSuggestedYMax,
        transformToBarData,
        createTimeoutBackgroundPlugin,
        createMedianLinePlugin,
        createHoverHighlightPlugin,
        createHeatmapGradient,
        createExternalTooltipHandler,
        renderLatencyChart,
        getTimeParamsFromURL,
        updateURLTimeParams
    };
})();
