package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	EventGeneralThreat = "Общая угроза БПЛА"
	EventUAVDetected   = "Обнаружен БПЛА"
	EventThreatCancel  = "Отмена общей угрозы"
)

type Event struct {
	Type     string    `json:"событие"`
	TimeStr  string    `json:"время события"`
	Location string    `json:"место"`
	ParsedAt time.Time `json:"-"`
}

type Point struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

// TrackCluster описывает отдельную цель и её уточняемый вектор
type TrackCluster struct {
	ID         int       `json:"id"`
	Points     []Point   `json:"points"`
	Districts  []string  `json:"districts"`
	LastUpdate time.Time `json:"-"`
	X1         float64   `json:"x1"`
	Y1         float64   `json:"y1"`
	X2         float64   `json:"x2"`
	Y2         float64   `json:"y2"`
	Azimuth    float64   `json:"azimuth"`
	Confidence int       `json:"confidence"`
}

type MapState struct {
	GeneralThreat bool              `json:"general_threat"`
	Highlighted   map[string]string `json:"highlighted"`
	Vectors       []TrackCluster    `json:"vectors"`
	RecentEvents  []Event           `json:"recent_events"`
}

// GeoJSON структуры для парсинга контуров районов OSM
type GeoJSONCollection struct {
	Type     string           `json:"type"`
	Features []GeoJSONFeature `json:"features"`
}

type GeoJSONFeature struct {
	Type       string                 `json:"type"`
	Properties map[string]interface{} `json:"properties"`
	Geometry   GeoJSONGeometry        `json:"geometry"`
}

type GeoJSONGeometry struct {
	Type        string          `json:"type"`
	Coordinates json.RawMessage `json:"coordinates"`
}

var (
	stateMu         sync.RWMutex
	generalThreat   bool
	highlighted     = make(map[string]time.Time)
	detections      []Event
	recentEvents    []Event
	districtCenters = make(map[string]Point)
)

// Границы проекции Ленинградской области (Lon: 27.6..35.8, Lat: 58.4..61.3)
const (
	minLon = 27.6
	maxLon = 35.8
	minLat = 58.35
	maxLat = 61.35
	svgW   = 1000.0
	svgH   = 720.0
)

// lonLatToSVG переводит географические координаты в SVG с учетом косинуса широты (~60° с.ш.)
func lonLatToSVG(lon, lat float64) Point {
	cosLat := math.Cos(59.8 * math.Pi / 180.0)
	scaleX := svgW / ((maxLon - minLon) * cosLat)
	scaleY := svgH / (maxLat - minLat)
	scale := math.Min(scaleX, scaleY)

	x := (lon-minLon)*cosLat*scale + 25
	y := (maxLat-lat)*scale + 15
	return Point{X: math.Round(x*10) / 10, Y: math.Round(y*10) / 10}
}

func main() {
	initDistrictCenters()

	port := resolvePort("config.ini", 8080)
	log.Printf("Сервис запускается на порту %d...", port)

	go watchEventLog("event.log")

	mux := http.NewServeMux()
	mux.Handle("/", getWebHandler())
	mux.HandleFunc("/api/state", handleGetState)
	mux.HandleFunc("/event", handlePostEvent)

	addr := fmt.Sprintf(":%d", port)
	log.Printf("Веб-интерфейс: http://localhost%s", addr)
	if err := http.ListenAndServe(addr, mux); err != nil {
		log.Fatalf("Ошибка запуска сервера: %v", err)
	}
}

// initDistrictCenters вычисляет центроиды из embedded districts.geojson
func initDistrictCenters() {
	data, err := webFiles.ReadFile("web/districts.geojson")
	if err != nil {
		log.Printf("Внимание: web/districts.geojson не найден: %v", err)
		return
	}

	var col GeoJSONCollection
	if err := json.Unmarshal(data, &col); err != nil {
		log.Printf("Ошибка парсинга GeoJSON: %v", err)
		return
	}

	for _, feat := range col.Features {
		name, _ := feat.Properties["name"].(string)
		if name == "" {
			continue
		}
		var sumX, sumY float64
		var count float64

		addRing := func(ring [][]float64) {
			for _, pt := range ring {
				if len(pt) >= 2 {
					p := lonLatToSVG(pt[0], pt[1])
					sumX += p.X
					sumY += p.Y
					count++
				}
			}
		}

		if feat.Geometry.Type == "Polygon" {
			var poly [][][]float64
			if json.Unmarshal(feat.Geometry.Coordinates, &poly) == nil && len(poly) > 0 {
				addRing(poly[0])
			}
		} else if feat.Geometry.Type == "MultiPolygon" {
			var mpoly [][][][]float64
			if json.Unmarshal(feat.Geometry.Coordinates, &mpoly) == nil {
				for _, poly := range mpoly {
					if len(poly) > 0 {
						addRing(poly[0])
					}
				}
			}
		}

		if count > 0 {
			districtCenters[name] = Point{
				X: math.Round((sumX/count)*10) / 10,
				Y: math.Round((sumY/count)*10) / 10,
			}
		}
	}
	log.Printf("Загружено гео-центров районов: %d", len(districtCenters))
}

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

	for {
		ln, err := net.Listen("tcp", fmt.Sprintf(":%d", port))
		if err == nil {
			ln.Close()
			break
		}
		port++
	}

	content := fmt.Sprintf("[server]\nport=%d\n", port)
	_ = os.WriteFile(filename, []byte(content), 0644)
	return port
}

func watchEventLog(filename string) {
	file, err := os.OpenFile(filename, os.O_CREATE|os.O_RDONLY, 0644)
	if err != nil {
		return
	}
	defer file.Close()

	reader := bufio.NewReader(file)
	for {
		line, err := reader.ReadString('\n')
		if len(line) > 0 {
			processRawLine(strings.TrimSpace(line))
		}
		if err == io.EOF {
			time.Sleep(400 * time.Millisecond)
			continue
		}
		if err != nil {
			time.Sleep(1 * time.Second)
		}
	}
}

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

	f, err := os.OpenFile("event.log", os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if err == nil {
		f.WriteString(strings.TrimSpace(string(body)) + "\n")
		f.Close()
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	w.Write([]byte(`{"status":"ok"}`))
}

func processRawLine(line string) {
	if line == "" {
		return
	}
	var ev Event
	if err := json.Unmarshal([]byte(line), &ev); err != nil {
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
	if len(recentEvents) > 40 {
		recentEvents = recentEvents[:40]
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
		Vectors:       buildRefinedVectors(detections),
		RecentEvents:  recentEvents,
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(resp)
}

// buildRefinedVectors группирует события в треки и уточняет направление вектора атаки
func buildRefinedVectors(evs []Event) []TrackCluster {
	if len(evs) < 2 {
		return nil
	}

	var clusters []*TrackCluster
	const maxDistSVG = 240.0 // Максимальная дистанция между соседними отметками одного БПЛА
	const maxTimeGap = 35 * time.Minute

	for _, ev := range evs {
		pt, ok := districtCenters[ev.Location]
		if !ok {
			continue
		}

		var bestCluster *TrackCluster
		bestScore := math.MaxFloat64

		for _, c := range clusters {
			lastPt := c.Points[len(c.Points)-1]
			lastDistrict := c.Districts[len(c.Districts)-1]

			// Повтор в том же районе просто обновляет время
			if lastDistrict == ev.Location && ev.ParsedAt.Sub(c.LastUpdate) <= maxTimeGap {
				c.LastUpdate = ev.ParsedAt
				bestCluster = c
				break
			}

			dt := ev.ParsedAt.Sub(c.LastUpdate)
			if dt < 0 || dt > maxTimeGap {
				continue
			}

			dist := math.Hypot(pt.X-lastPt.X, pt.Y-lastPt.Y)
			if dist <= maxDistSVG && dist < bestScore {
				bestScore = dist
				bestCluster = c
			}
		}

		if bestCluster == nil {
			clusters = append(clusters, &TrackCluster{
				ID:         len(clusters) + 1,
				Points:     []Point{pt},
				Districts:  []string{ev.Location},
				LastUpdate: ev.ParsedAt,
			})
		} else if bestCluster.Districts[len(bestCluster.Districts)-1] != ev.Location {
			bestCluster.Points = append(bestCluster.Points, pt)
			bestCluster.Districts = append(bestCluster.Districts, ev.Location)
			bestCluster.LastUpdate = ev.ParsedAt
		}
	}

	var result []TrackCluster
	for _, c := range clusters {
		if len(c.Points) < 2 {
			continue
		}
		refineTrajectory(c)
		result = append(result, *c)
	}
	return result
}

// refineTrajectory уточняет вектор с учетом всех точек трека (взвешенное сглаживание к последней точке)
func refineTrajectory(c *TrackCluster) {
	n := len(c.Points)
	pFirst := c.Points[0]
	pLast := c.Points[n-1]

	if n == 2 {
		c.X1, c.Y1 = pFirst.X, pFirst.Y
		c.X2, c.Y2 = pLast.X, pLast.Y
	} else {
		// Уточняем начальную опорную точку через взвешенный центр предыдущих точек,
		// чтобы вектор сглаживал зигзаги и точнее указывал текущее направление прорыва
		var sumX, sumY, wSum float64
		for i := 0; i < n-1; i++ {
			weight := float64(i + 1)
			sumX += c.Points[i].X * weight
			sumY += c.Points[i].Y * weight
			wSum += weight
		}
		c.X1 = math.Round((sumX/wSum)*10) / 10
		c.Y1 = math.Round((sumY/wSum)*10) / 10
		c.X2 = pLast.X
		c.Y2 = pLast.Y
	}

	dx := c.X2 - c.X1
	dy := c.Y2 - c.Y1
	// Азимут в градусах (0° = Север, 90° = Восток)
	deg := math.Atan2(dx, -dy) * 180.0 / math.Pi
	if deg < 0 {
		deg += 360.0
	}
	c.Azimuth = math.Round(deg)
	c.Confidence = n
}
