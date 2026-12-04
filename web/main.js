document.addEventListener('DOMContentLoaded', async () => {
    const popup = document.getElementById('context-popup');
    const popupTitle = document.getElementById('popup-title');
    const popupBody = document.getElementById('popup-body');
    const threatVignette = document.getElementById('threat-vignette');
    const threatBadge = document.getElementById('threat-badge');
    const vectorsList = document.getElementById('vectors-list');
    const eventsList = document.getElementById('events-list');

    let selectedDistrict = null;
    let currentState = { highlighted: {}, vectors: [], recent_events: [], general_threat: false };

    // Инициализация модуля карты
    const map = new TacticalMap({
        districtsLayerId: 'districts-layer',
        labelsLayerId: 'labels-layer',
        vectorsLayerId: 'vectors-layer',
        gridLayerId: 'grid-layer',
        onDistrictClick: (clientX, clientY, name) => {
            selectedDistrict = name;
            showContextPopup(clientX, clientY, name);
        }
    });

    map.drawGrid();
    await map.loadGeoJSON('districts.geojson');

    // Управление контекстным окном района
    function showContextPopup(clientX, clientY, name) {
        const containerRect = document.querySelector('.map-container').getBoundingClientRect();
        let left = clientX - containerRect.left + 14;
        let top = clientY - containerRect.top + 14;

        if (left + 255 > containerRect.width) left -= 265;
        if (top + 150 > containerRect.height) top -= 160;

        popup.style.left = `${left}px`;
        popup.style.top = `${top}px`;
        popupTitle.textContent = `${name} район`;

        const detectedTime = (currentState.highlighted || {})[name];
        if (detectedTime) {
            popupBody.innerHTML = `<span style="color:#ef4444;font-weight:bold;">● ОБНАРУЖЕН БПЛА</span><br>Время фиксации: ${detectedTime}`;
        } else {
            popupBody.innerHTML = `<span style="color:#38bdf8;">● Угроз не зафиксировано</span><br>Сектор под наблюдением`;
        }

        popup.classList.remove('hidden');
    }

    document.getElementById('popup-close').addEventListener('click', () => popup.classList.add('hidden'));
    document.addEventListener('click', (e) => {
        if (!popup.contains(e.target)) popup.classList.add('hidden');
    });

    // Отправка событий на сервер
    async function sendEvent(type, location = '') {
        const now = new Date();
        const pad = n => String(n).padStart(2, '0');
        const timeStr = `${now.getFullYear()}-${pad(now.getMonth() + 1)}-${pad(now.getDate())} ${pad(now.getHours())}:${pad(now.getMinutes())}:${pad(now.getSeconds())}`;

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

    document.getElementById('btn-sim-detect').addEventListener('click', () => {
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

    // Опрос состояния и обновление интерфейса
    async function fetchState() {
        try {
            const res = await fetch('/api/state');
            currentState = await res.json();
            renderUI();
        } catch (err) {
            console.error('Ошибка связи с сервером:', err);
        }
    }

    function renderUI() {
        // 1. Индикатор общей угрозы и виньетка экрана
        if (currentState.general_threat) {
            threatBadge.textContent = 'ВНИМАНИЕ: ОБЩАЯ УГРОЗА БПЛА';
            threatBadge.className = 'badge badge-danger';
            threatVignette.classList.add('active');
        } else {
            threatBadge.textContent = 'ОБСТАНОВКА ШТАТНАЯ';
            threatBadge.className = 'badge badge-normal';
            threatVignette.classList.remove('active');
        }

        // 2. Обновление карты (подсветка + тактические стрелки)
        map.updateHighlights(currentState.highlighted);
        map.renderVectors(currentState.vectors);

        // 3. Список активных векторов в сайдбаре
        vectorsList.innerHTML = '';
        const vectors = currentState.vectors || [];
        if (vectors.length === 0) {
            vectorsList.innerHTML = '<li class="muted">Ожидание серии отметок (от 2 районов)</li>';
        } else {
            vectors.forEach(v => {
                const li = document.createElement('li');
                li.className = 'danger';
                const route = (v.districts || []).join(' → ');
                li.innerHTML = `<strong>Цель #${v.id} • Азимут ${v.azimuth}°</strong><br><span class="muted">${route}</span>`;
                vectorsList.appendChild(li);
            });
        }

        // 4. Журнал событий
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
