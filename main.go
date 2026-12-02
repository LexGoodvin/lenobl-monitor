package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Типы событий
const (
	EventGeneralThreat = "Общая угроза БПЛА"
	EventUAVDetected   = "Обнаружен БПЛА"
	EventThreatCancel  = "Отмена общей угрозы"
)

// Event представляет входящее JSON-событие
type Event struct {
	Type     string    `json:"событие"`
	TimeStr  string    `json:"время события"`
	Location string    `json:"место"`
	ParsedAt time.Time `json:"-"`
}

// Point хранит условные координаты центров районов (в системе координат SVG 0..1000)
type Point struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

// Vector описывает рассчитанную траекторию движения
type Vector struct {
	FromDistrict string  `json:"from"`
	ToDistrict   string  `json:"to"`
	X1           float64 `json:"x1"`
	Y1           float64 `json:"y1"`
	X2           float64 `json:"x2"`
	Y2           float64 `json:"y2"`
	Confidence   int     `json:"confidence"` // Количество подтвержденных точек в цепочке
}

// MapState отправляется на фронтенд
type MapState struct {
	GeneralThreat bool               `json:"general_threat"`
	Highlighted   map[string]string  `json:"highlighted"` // Район -> время последнего обнаружения
	Vectors       []Vector           `json:"vectors"`
	RecentEvents  []Event            `json:"recent_events"`
}

var (
	stateMu       sync.RWMutex
	generalThreat bool
	highlighted   = make(map[string]time.Time)
	detections    []Event
	recentEvents  []Event
)

// Координаты центров районов ЛО для построения векторов (соответствуют SVG в index.html)
var districtCenters = map[string]Point{
	"Выборгский":       {X: 230, Y: 180},
	"Приозерский":      {X: 370, Y: 140},
	"Всеволожский":     {X: 430, Y: 310},
	"Кировский":        {X: 520, Y: 380},
	"Волховский":       {X: 620, Y: 350},
	"Лодейнопольский":  {X: 750, Y: 250},
	"Подпорожский":     {X: 880, Y: 200},
	"Тихвинский":       {X: 780, Y: 430},
	"Бокситогорский":   {X: 850, Y: 550},
	"Киришский":        {X: 610, Y: 500},
	"Тосненский":       {X: 480, Y: 470},
	"Гатчинский":       {X: 370, Y: 460},
	"Ломоносовский":    {X: 280, Y: 390},
	"Кингисеппский":    {X: 160, Y: 430},
	"Сланцевский":      {X: 140, Y: 540},
	"Волосовский":      {X: 260, Y: 480},
	"Лужский":          {X: 330, Y: 610},
}

func main() {
	port := resolvePort("config.ini", 8080)
	log.Printf("Сервис запускается на порту %d...", port)

	// Запускаем фоновый мониторинг event.log
	go watchEventLog("event.log")

	mux := http.NewServeMux()
	mux.Handle("/", getWebHandler())
	mux.HandleFunc("/api/state", handleGetState)
	mux.HandleFunc("/event", handlePostEvent)

	addr := fmt.Sprintf(":%d", port)
	log.Printf("Веб-интерфейс доступен по адресу: http://localhost%s", addr)
	if err := http.ListenAndServe(addr, mux); err != nil {
		log.Fatalf("Ошибка запуска сервера: %v", err)
	}
}

// resolvePort читает порт из config.ini или ищет свободный начиная с defaultPort
func resolvePort(filename string, defaultPort int) int {
	port := defaultPort
	if data, err := os.ReadFile(filename); err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, "port=") {
				if p, err := strconv.Atoi(strings.TrimPrefix(line, "port=")); err == nil && p > 0 {
					port = p
				}
			}
		}
	}

	// Проверяем доступность порта, если занят — инкрементируем
	for {
		ln, err := net.Listen("tcp", fmt.Sprintf(":%d", port))
		if err == nil {
			ln.Close()
			break
		}
		log.Printf("Порт %d занят, пробуем %d...", port, port+1)
		port++
	}

	// Записываем актуальный порт в config.ini
	content := fmt.Sprintf("[server]\nport=%d\n", port)
	if err := os.WriteFile(filename, []byte(content), 0644); err != nil {
		log.Printf("Не удалось записать %s: %v", filename, err)
	}
	return port
}

// watchEventLog читает существующий event.log и отслеживает появление новых строк
func watchEventLog(filename string) {
	file, err := os.OpenFile(filename, os.O_CREATE|os.O_RDONLY, 0644)
	if err != nil {
		log.Printf("Ошибка открытия %s: %v", filename, err)
		return
	}
	defer file.Close()

	reader := bufio.NewReader(file)
	for {
		line, err := reader.ReadString('\n')
		if len(line) > 0 {
			processRawLine(strings.TrimSpace(line), false)
		}
		if err == io.EOF {
			time.Sleep(500 * time.Millisecond)
			continue
		}
		if err != nil {
			log.Printf("Ошибка чтения %s: %v", filename, err)
			time.Sleep(1 * time.Second)
		}
	}
}

// handlePostEvent принимает JSON по HTTP и дописывает его в event.log
func handlePostEvent(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, "Bad request", http.StatusBadRequest)
		return
	}

	var ev Event
	if err := json.Unmarshal(body, &ev); err != nil {
		http.Error(w, "Invalid JSON", http.StatusBadRequest)
		return
	}

	// Записываем в файл (watcher подхватит или сразу применим)
	f, err := os.OpenFile("event.log", os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if err == nil {
		f.WriteString(strings.TrimSpace(string(body)) + "\n")
		f.Close()
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	w.Write([]byte(`{"status":"ok"}`))
}

func processRawLine(line string, _ bool) {
	if line == "" {
		return
	}
	var ev Event
	if err := json.Unmarshal([]byte(line), &ev); err != nil {
		log.Printf("Пропущена некорректная строка лога: %s", line)
		return
	}

	t, err := time.Parse("2006-01-02 15:04:05", ev.TimeStr)
	if err != nil {
		t, err = time.Parse(time.RFC3339, ev.TimeStr)
		if err != nil {
			t = time.Now()
		}
	}
	ev.ParsedAt = t

	stateMu.Lock()
	defer stateMu.Unlock()

	recentEvents = append([]Event{ev}, recentEvents...)
	if len(recentEvents) > 30 {
		recentEvents = recentEvents[:30]
	}

	switch ev.Type {
	case EventGeneralThreat:
		generalThreat = true
	case EventThreatCancel:
		generalThreat = false
		highlighted = make(map[string]time.Time)
		detections = nil
	case EventUAVDetected:
		if _, exists := districtCenters[ev.Location]; exists {
			highlighted[ev.Location] = ev.ParsedAt
			detections = append(detections, ev)
		}
	}
}

// handleGetState возвращает текущее состояние карты и рассчитанные векторы
func handleGetState(w http.ResponseWriter, r *http.Request) {
	stateMu.RLock()
	defer stateMu.RUnlock()

	hlMap := make(map[string]string)
	for k, v := range highlighted {
		hlMap[k] = v.Format("15:04:05")
	}

	resp := MapState{
		GeneralThreat: generalThreat,
		Highlighted:   hlMap,
		Vectors:       calculateVectors(detections),
		RecentEvents:  recentEvents,
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(resp)
}

// calculateVectors строит и уточняет векторы по цепочке последовательных обнаружений
func calculateVectors(evs []Event) []Vector {
	if len(evs) < 2 {
		return nil
	}

	// Убираем дубликаты подряд в одном и том же районе
	var chain []Event
	for _, e := range evs {
		if len(chain) == 0 || chain[len(chain)-1].Location != e.Location {
			chain = append(chain, e)
		}
	}
	if len(chain) < 2 {
		return nil
	}

	var vectors []Vector
	// Строим уточненный вектор от первой точки цепочки к последней (сглаживание траектории)
	// и промежуточные сегменты для наглядности
	for i := 0; i < len(chain)-1; i++ {
		p1 := districtCenters[chain[i].Location]
		p2 := districtCenters[chain[i+1].Location]
		vectors = append(vectors, Vector{
			FromDistrict: chain[i].Location,
			ToDistrict:   chain[i+1].Location,
			X1:           p1.X,
			Y1:           p1.Y,
			X2:           p2.X,
			Y2:           p2.Y,
			Confidence:   i + 2,
		})
	}

	// Если точек >= 3, добавляем главный результирующий (уточненный) вектор через линейную регрессию / тренд
	if len(chain) >= 3 {
		start := districtCenters[chain[0].Location]
		end := districtCenters[chain[len(chain)-1].Location]
		vectors = append(vectors, Vector{
			FromDistrict: chain[0].Location + " (тренд)",
			ToDistrict:   chain[len(chain)-1].Location,
			X1:           start.X,
			Y1:           start.Y,
			X2:           end.X,
			Y2:           end.Y,
			Confidence:   len(chain),
		})
	}

	return vectors
}
