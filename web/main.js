document.addEventListener('DOMContentLoaded', () => {
    const districts = document.querySelectorAll('.district');
    const labelsLayer = document.getElementById('labels-layer');
    const vectorsLayer = document.getElementById('vectors-layer');
    const popup = document.getElementById('context-popup');
    const popupTitle = document.getElementById('popup-title');
    const popupBody = document.getElementById('popup-body');
    const btnSimDetect = document.getElementById('btn-sim-detect');

    let selectedDistrict = null;
    let currentState = { highlighted: {}, vectors: [], recent_events: [], general_threat: false };

    // Автоматически расставляем текстовые подписи в центрах полигонов районов
    districts.forEach(poly => {
        const name = poly.dataset.name;
        const bbox = poly.getBBox();
        const text = document.createElementNS('http://w3.org', 'text');
        text.setAttribute('x', bbox.x + bbox.width / 2);
        text.setAttribute('y', bbox.y + bbox.height / 2);
        text.setAttribute('class', 'district-label');
        text.textContent = name;
        labelsLayer.appendChild(text);

        // Клик по району вызывает контекстное окно
        poly.addEventListener('click', (e) => {
            e.stopPropagation();
            selectedDistrict = name;
            showContextPopup(e.clientX, e.clientY, name);
        });
    });

    function showContextPopup(clientX, clientY, name) {
        const containerRect = document.querySelector('.map-container').getBoundingClientRect();
        let left = clientX - containerRect.left + 12;
        let top = clientY - containerRect.top + 12;

        if (left + 250 > containerRect.width) left -= 260;
        if (top + 150 > containerRect.height) top -= 160;

        popup.style.left = `${left}px`;
        popup.style.top = `${top}px`;
        popupTitle.textContent = `${name} район`;

        const detectedTime = currentState.highlighted[name];
        if (detectedTime) {
            popupBody.innerHTML = `<span style="color:#ef4444;font-weight:bold;">● ОБНАРУЖЕН БПЛА</span><br>Время фиксации: ${detectedTime}`;
        } else {
            popupBody.innerHTML = `<span style="color:#38bdf8;">● Угроз не зафиксировано</span><br>Сектор под наблюдением`;
        }

        popup.classList.remove('hidden');
    }

    document.getElementById('popup-close').addEventListener('click', () => {
        popup.classList.add('hidden');
    });

    document.addEventListener('click', (e) => {
        if (!popup.contains(e.target)) {
            popup.classList.add('hidden');
        }
    });

    // Отправка тестового события на /event
    async function sendEvent(type, location = '') {
        const now = new Date();
        const timeStr = now.toISOString().replace('T', ' ').substring(0, 19);
        await fetch('/event', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({
                "событие": type,
                "время события": timeStr,
                "место": location
            })
        });
        fetchState();
    }

    btnSimDetect.addEventListener('click', () => {
        if (selectedDistrict) {
            sendEvent('Обнаружен БПЛА', selectedDistrict);
            popup.classList.add('hidden');
        }
    });

    document.getElementById('btn-threat-on').addEventListener('click', () => {
        sendEvent('Общая угроза БПЛА', 'Ленинградская область');
    });

    document.getElementById('btn-threat-off').addEventListener('click', () => {
        sendEvent('Отмена общей угрозы', 'Ленинградская область');
    });

    // Получение актуального состояния с бэкенда
    async function fetchState() {
        try {
            const res = await fetch('/api/state');
            currentState = await res.json();
            renderState();
        } catch (err) {
            console.error('Ошибка опроса сервера:', err);
        }
    }

    function renderState() {
        // 1. Статус общей угрозы
        const badge = document.getElementById('threat-badge');
        if (currentState.general_threat) {
            badge.textContent = 'ВНИМАНИЕ: ОБЩАЯ УГРОЗА БПЛА';
            badge.className = 'badge badge-danger';
        } else {
            badge.textContent = 'ОБСТАНОВКА ШТАТНАЯ';
            badge.className = 'badge badge-normal';
        }

        // 2. Подсветка районов
        const hl = currentState.highlighted || {};
        districts.forEach(poly => {
            const name = poly.dataset.name;
            if (hl[name]) {
                poly.classList.add('alert');
            } else {
                poly.classList.remove('alert');
            }
        });

        // 3. Отрисовка векторов
        vectorsLayer.innerHTML = '';
        const vectorsList = document.getElementById('vectors-list');
        vectorsList.innerHTML = '';

        const vectors = currentState.vectors || [];
        if (vectors.length === 0) {
            vectorsList.innerHTML = '<li class="muted">Недостаточно точек для расчета вектора</li>';
        } else {
            vectors.forEach(v => {
                const isTrend = v.from.includes('(тренд)');
                const line = document.createElementNS('http://w3.org', 'line');
                line.setAttribute('x1', v.x1);
                line.setAttribute('y1', v.y1);
                line.setAttribute('x2', v.x2);
                line.setAttribute('y2', v.y2);
                line.setAttribute('class', isTrend ? 'vector-trend' : 'vector-line');
                line.setAttribute('marker-end', isTrend ? 'url(#arrowhead-trend)' : 'url(#arrowhead)');
                vectorsLayer.appendChild(line);

                const li = document.createElement('li');
                if (isTrend) li.className = 'danger';
                li.textContent = `${v.from} → ${v.to} (точек: ${v.confidence})`;
                vectorsList.appendChild(li);
            });
        }

        // 4. Журнал событий
        const eventsList = document.getElementById('events-list');
        eventsList.innerHTML = '';
        (currentState.recent_events || []).forEach(ev => {
            const li = document.createElement('li');
            if (ev['событие'] !== 'Отмена общей угрозы') {
                li.className = 'danger';
            }
            li.innerHTML = `<strong>${ev['событие']}</strong><br><span class="muted">${ev['место']} • ${ev['время события']}</span>`;
            eventsList.appendChild(li);
        });
    }

    fetchState();
    setInterval(fetchState, 1500);
});
