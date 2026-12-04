class TacticalMap {
    constructor(options) {
        this.SVG_NS = document.getElementById('lo-map').namespaceURI;
        this.districtsLayer = document.getElementById(options.districtsLayerId);
        this.labelsLayer = document.getElementById(options.labelsLayerId);
        this.vectorsLayer = document.getElementById(options.vectorsLayerId);
        this.gridLayer = document.getElementById(options.gridLayerId);
        this.onDistrictClick = options.onDistrictClick || (() => {});

        this.districtElements = {};

        // Параметры гео-проекции (синхронизированы с main.go)
        this.MIN_LON = 27.6;
        this.MAX_LON = 35.8;
        this.MIN_LAT = 58.35;
        this.MAX_LAT = 61.35;
        this.SVG_W = 1000.0;
        this.SVG_H = 720.0;
    }

    lonLatToSVG(lon, lat) {
        const cosLat = Math.cos(59.8 * Math.PI / 180.0);
        const scaleX = this.SVG_W / ((this.MAX_LON - this.MIN_LON) * cosLat);
        const scaleY = this.SVG_H / (this.MAX_LAT - this.MIN_LAT);
        const scale = Math.min(scaleX, scaleY);
        const x = (lon - this.MIN_LON) * cosLat * scale + 25;
        const y = (this.MAX_LAT - lat) * scale + 15;
        return [Math.round(x * 10) / 10, Math.round(y * 10) / 10];
    }

    drawGrid() {
        for (let x = 50; x < this.SVG_W; x += 50) {
            const line = document.createElementNS(this.SVG_NS, 'line');
            line.setAttribute('x1', x);
            line.setAttribute('y1', 0);
            line.setAttribute('x2', x);
            line.setAttribute('y2', this.SVG_H);
            line.setAttribute('class', 'grid-line');
            this.gridLayer.appendChild(line);
        }
        for (let y = 50; y < this.SVG_H; y += 50) {
            const line = document.createElementNS(this.SVG_NS, 'line');
            line.setAttribute('x1', 0);
            line.setAttribute('y1', y);
            line.setAttribute('x2', this.SVG_W);
            line.setAttribute('y2', y);
            line.setAttribute('class', 'grid-line');
            this.gridLayer.appendChild(line);
        }
    }

    async loadGeoJSON(url) {
        const res = await fetch(url);
        const geo = await res.json();

        const ringToPath = (ring) => {
            return ring.map((coord, idx) => {
                const [x, y] = this.lonLatToSVG(coord[0], coord[1]);
                return `${idx === 0 ? 'M' : 'L'}${x},${y}`;
            }).join(' ') + ' Z ';
        };

        geo.features.forEach(feature => {
            const name = feature.properties.name;
            if (!name) return;

            let pathData = '';
            const geom = feature.geometry;

            if (geom.type === 'Polygon') {
                geom.coordinates.forEach(ring => { pathData += ringToPath(ring); });
            } else if (geom.type === 'MultiPolygon') {
                geom.coordinates.forEach(poly => {
                    poly.forEach(ring => { pathData += ringToPath(ring); });
                });
            }

            const path = document.createElementNS(this.SVG_NS, 'path');
            path.setAttribute('d', pathData);
            path.setAttribute('class', 'district');
            path.setAttribute('data-name', name);

            path.addEventListener('click', (e) => {
                e.stopPropagation();
                this.onDistrictClick(e.clientX, e.clientY, name);
            });

            this.districtsLayer.appendChild(path);
            this.districtElements[name] = path;

            // Подпись района по центру bounding box
            const bbox = path.getBBox();
            const text = document.createElementNS(this.SVG_NS, 'text');
            text.setAttribute('x', bbox.x + bbox.width / 2);
            text.setAttribute('y', bbox.y + bbox.height / 2);
            text.setAttribute('class', 'district-label');
            text.textContent = name;
            this.labelsLayer.appendChild(text);
        });
    }

    updateHighlights(highlightedMap) {
        const hl = highlightedMap || {};
        Object.entries(this.districtElements).forEach(([name, el]) => {
            if (hl[name]) {
                el.classList.add('alert');
            } else {
                el.classList.remove('alert');
            }
        });
    }

    renderVectors(vectors) {
        this.vectorsLayer.innerHTML = '';
        (vectors || []).forEach(v => {
            // Опорные точки маршрута
            (v.points || []).forEach(pt => {
                const dot = document.createElementNS(this.SVG_NS, 'circle');
                dot.setAttribute('cx', pt.x);
                dot.setAttribute('cy', pt.y);
                dot.setAttribute('r', 3.5);
                dot.setAttribute('class', 'tactical-waypoint');
                this.vectorsLayer.appendChild(dot);
            });

            // Тактическая стрелка атаки
            const arrow = this._createTacticalArrowSVG(v.x1, v.y1, v.x2, v.y2, v.confidence);
            if (arrow) {
                this.vectorsLayer.appendChild(arrow);
            }
        });
    }

    _createTacticalArrowSVG(x1, y1, x2, y2, confidence) {
        const dx = x2 - x1;
        const dy = y2 - y1;
        const len = Math.hypot(dx, dy);
        if (len < 15) return null;

        const ux = dx / len;
        const uy = dy / len;
        const nx = -uy;
        const ny = ux;

        const scale = Math.min(1.35, 0.9 + confidence * 0.12);
        const headLen = Math.min(len * 0.42, 34 * scale);
        const headHalfW = 16 * scale;
        const neckHalfW = 6.5 * scale;
        const tailHalfW = 11 * scale;
        const notchDepth = 9 * scale;

        const neckX = x2 - ux * headLen;
        const neckY = y2 - uy * headLen;
        const notchX = x1 + ux * notchDepth;
        const notchY = y1 + uy * notchDepth;

        const pts = [
            [notchX, notchY],
            [x1 + nx * tailHalfW, y1 + ny * tailHalfW],
            [neckX + nx * neckHalfW, neckY + ny * neckHalfW],
            [neckX + nx * headHalfW, neckY + ny * headHalfW],
            [x2, y2],
            [neckX - nx * headHalfW, neckY - ny * headHalfW],
            [neckX - nx * neckHalfW, neckY - ny * neckHalfW],
            [x1 - nx * tailHalfW, y1 - ny * tailHalfW]
        ];

        const poly = document.createElementNS(this.SVG_NS, 'polygon');
        poly.setAttribute('points', pts.map(p => `${p[0].toFixed(1)},${p[1].toFixed(1)}`).join(' '));
        poly.setAttribute('class', 'tactical-arrow');
        return poly;
    }
}
