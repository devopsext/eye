package handler

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"text/template"
	"time"

	"github.com/devopsext/eye/common"
	sreCommon "github.com/devopsext/sre/common"
	"github.com/devopsext/utils"
	"github.com/gorilla/websocket"
)

type HttpApplicationHandlerOptions struct {
	Path    string
	Page    string
	Idents  string
	History string
}

type HttpApplicationHandlerDataPoint struct {
	Timestamp time.Time `json:"timestamp"`
	Metric    string    `json:"metric"`
	Value     float64   `json:"value"`
	Max       float64   `json:"max"`
	Min       float64   `json:"min"`
	Median    float64   `json:"median"`
}

type HttpApplicationHandlerDataVerdict struct {
	Name        string `json:"name"`
	Impact      string `json:"impact"`
	Score       int    `json:"score"`
	Category    string `json:"category"`
	Description string `json:"description"`
}

type HttpApplicationHandlerDataModel struct {
	Name     string `json:"name"`
	State    string `json:"state"`
	Count    int    `json:"count"`
	Trained  int    `json:"trained"`
	Detected int    `json:"detected"`
}

type HttpApplicationHandlerData struct {
	Name      string                                       `json:"name"`
	Ident     string                                       `json:"ident"`
	Kind      string                                       `json:"kind"`
	Dimension string                                       `json:"dimension"`
	Timestamp time.Time                                    `json:"timestamp"`
	Points    []HttpApplicationHandlerDataPoint            `json:"points"`
	Verdict   *HttpApplicationHandlerDataVerdict           `json:"verdict"`
	Hosts     map[string][]HttpApplicationHandlerDataPoint `json:"hosts"`
	Model     *HttpApplicationHandlerDataModel             `json:"model"`
}

type HttpApplicationInfo struct {
	Name      string `json:"application"`
	Kind      string `json:"kind"`
	Dimension string `json:"dimension"`
}

type HttpApplicationHandler struct {
	options       HttpApplicationHandlerOptions
	observability *common.Observability
	logger        sreCommon.Logger
	meter         sreCommon.Meter
	page          string
	//
	wsMutex     sync.Mutex
	wsClients   map[*websocket.Conn]*regexp.Regexp
	wsUpgrader  websocket.Upgrader
	datachannel chan HttpApplicationHandlerData
	//
	listMutex sync.Mutex
	listMap   map[string]*HttpApplicationInfo
	//
	//
	historyMutex    sync.Mutex
	historyMap      map[string]map[common.Stamp]*HttpApplicationHandlerData
	historyDuration time.Duration
	//
	reIdents *regexp.Regexp
}

const (
	HttpApplicationHandlerWebsocketPath = "/ws"
	HttpApplicationHandlerActivePath    = "/active"
	HttpApplicationHandlerListPath      = "/list"
	HttpApplicationHandlerHistoryPath   = "/history"
)

// HttpApplicationHandlerDataPoint

func NewHttpApplicationHandlerDataPoint(timestamp time.Time, metric string, value, min, max, med float64) HttpApplicationHandlerDataPoint {
	return HttpApplicationHandlerDataPoint{
		Timestamp: timestamp,
		Metric:    metric,
		Value:     value,
		Min:       min,
		Max:       max,
		Median:    med,
	}
}

// HttpApplicationHandler

func (h *HttpApplicationHandler) Name() string {
	return "HttpApplication"
}

func (h *HttpApplicationHandler) Path() string {
	return h.options.Path
}

func (h *HttpApplicationHandler) updateWsClients() {

	for {
		data := <-h.datachannel
		h.wsMutex.Lock()
		for client, re := range h.wsClients {

			if data.Model != nil {
				_ = client.WriteJSON(data)
				continue
			}

			if re == nil {
				continue
			}

			if re.MatchString(data.Ident) {
				_ = client.WriteJSON(data)
				continue
			}
		}
		h.wsMutex.Unlock()
	}
}

func (h *HttpApplicationHandler) Start() {
	go h.updateWsClients()
}

func (h *HttpApplicationHandler) updateHistory(data *HttpApplicationHandlerData) {

	h.historyMutex.Lock()
	defer h.historyMutex.Unlock()

	stamp := common.TimeToStamp(data.Timestamp)

	mIdent, ok := h.historyMap[data.Ident]
	if !ok {
		mIdent = make(map[common.Stamp]*HttpApplicationHandlerData)
		mIdent[stamp] = data
	} else {
		mStamp, ok := mIdent[stamp]
		if !ok {
			mStamp = data
		}
		mIdent[stamp] = mStamp
	}
	// keep stamps only fresh data
	if h.historyDuration > 0 {
		m := make(map[common.Stamp]*HttpApplicationHandlerData)
		minT := data.Timestamp.Add(-h.historyDuration)
		minS := common.TimeToStamp(minT)
		for s, v := range mIdent {
			if s < minS {
				continue
			}
			m[s] = v
		}
		h.historyMap[data.Ident] = m
	} else {
		h.historyMap[data.Ident] = mIdent
	}

}

func (h *HttpApplicationHandler) Frame(frame common.ModelFrame) {

	if utils.IsEmpty(frame) {
		return
	}

	ident := frame.Ident()
	if utils.IsEmpty(ident) {
		return
	}

	af, ok := frame.(common.ModelApplicationFrame)
	if !ok {
		h.logger.Debug("%s: Frame %s is not supported. Skipped", h.Name(), ident)
		return
	}

	// fulfill applications

	h.listMutex.Lock()
	defer h.listMutex.Unlock()

	info := h.listMap[ident]
	if info == nil {
		info = &HttpApplicationInfo{}
	}
	info.Name = af.Name()
	info.Kind = af.Kind()
	info.Dimension = af.Dimension()
	h.listMap[ident] = info

	if h.reIdents != nil && !h.reIdents.MatchString(ident) {
		return
	}

	ts := af.Timestamp()

	points := []HttpApplicationHandlerDataPoint{}

	inReq := af.InRequests()
	if !utils.IsEmpty(inReq) {
		points = append(points, NewHttpApplicationHandlerDataPoint(ts, "InRequests", inReq.Value(), inReq.Min(), inReq.Max(), inReq.Median()))
	}

	inThru := af.InThroughput()
	if !utils.IsEmpty(inThru) {
		points = append(points, NewHttpApplicationHandlerDataPoint(ts, "InThroughput", inThru.Value(), inThru.Min(), inThru.Max(), inThru.Median()))
	}

	inLat := af.InLatency()
	if !utils.IsEmpty(inLat) {
		points = append(points, NewHttpApplicationHandlerDataPoint(ts, "InLatency", inLat.Value(), inLat.Min(), inLat.Max(), inLat.Median()))
	}

	inErr := af.InErrors()
	if !utils.IsEmpty(inErr) {
		points = append(points, NewHttpApplicationHandlerDataPoint(ts, "InErrors", inErr.Value(), inErr.Min(), inErr.Max(), inErr.Median()))
	}

	//
	outReq := af.OutRequests()
	if !utils.IsEmpty(outReq) {
		points = append(points, NewHttpApplicationHandlerDataPoint(ts, "OutRequests", outReq.Value(), outReq.Min(), outReq.Max(), outReq.Median()))
	}

	outThru := af.OutThroughput()
	if !utils.IsEmpty(outThru) {
		points = append(points, NewHttpApplicationHandlerDataPoint(ts, "OutThroughput", outThru.Value(), outThru.Min(), outThru.Max(), outThru.Median()))
	}

	outLat := af.OutLatency()
	if !utils.IsEmpty(outLat) {
		points = append(points, NewHttpApplicationHandlerDataPoint(ts, "OutLatency", outLat.Value(), outLat.Min(), outLat.Max(), outLat.Median()))
	}

	outErr := af.OutErrors()
	if !utils.IsEmpty(outErr) {
		points = append(points, NewHttpApplicationHandlerDataPoint(ts, "OutErrors", outErr.Value(), outErr.Min(), outErr.Max(), outErr.Median()))
	}

	//
	appCPU := af.CPU()
	if !utils.IsEmpty(appCPU) {
		points = append(points, NewHttpApplicationHandlerDataPoint(ts, "ApplicationCPU", appCPU.Value(), appCPU.Min(), appCPU.Max(), appCPU.Median()))
	}

	appMem := af.Memory()
	if !utils.IsEmpty(appMem) {
		points = append(points, NewHttpApplicationHandlerDataPoint(ts, "ApplicationMemory", appMem.Value(), appMem.Min(), appMem.Max(), appMem.Median()))
	}

	if len(points) == 0 {
		return
	}

	var verdict *HttpApplicationHandlerDataVerdict

	v := af.Verdict()
	if !utils.IsEmpty(v) {

		impact := common.CaseImpactToString(v.Impact())
		if !utils.IsEmpty(impact) {

			verdict = &HttpApplicationHandlerDataVerdict{
				Name:        v.Name(),
				Impact:      impact,
				Score:       v.Score(),
				Category:    common.CaseCategoryToString(v.Category()),
				Description: v.Description(),
			}
		}
	}

	data := HttpApplicationHandlerData{
		Name:      af.Name(),
		Kind:      af.Kind(),
		Dimension: af.Dimension(),
		Ident:     ident,
		Timestamp: af.Timestamp(),
		Points:    points,
		Verdict:   verdict,
	}

	hosts := af.Hosts()
	if len(hosts) > 0 {
		data.Hosts = make(map[string][]HttpApplicationHandlerDataPoint)
		for _, h := range hosts {

			name := h.Name()
			dataHostPoints, ok := data.Hosts[name]
			if !ok {
				dataHostPoints = []HttpApplicationHandlerDataPoint{}
			}

			ts := h.Timestamp()

			hostCPU := h.CPU()
			if !utils.IsEmpty(hostCPU) {
				dataHostPoints = append(dataHostPoints, NewHttpApplicationHandlerDataPoint(ts, "HostCPU", hostCPU.Value(), hostCPU.Min(), hostCPU.Max(), hostCPU.Median()))
			}
			hostMem := h.Memory()
			if !utils.IsEmpty(hostMem) {
				dataHostPoints = append(dataHostPoints, NewHttpApplicationHandlerDataPoint(ts, "HostMemory", hostMem.Value(), hostMem.Min(), hostMem.Max(), hostMem.Median()))
			}
			data.Hosts[name] = dataHostPoints
		}
	}
	h.datachannel <- data
	h.updateHistory(&data)
}

func (h *HttpApplicationHandler) State(model common.Model, state common.ModelState) {

	if utils.IsEmpty(model) {
		return
	}

	trained := 0
	detected := 0

	status := model.Status()
	if status != nil {
		trained = status.Trained
		detected = status.Detected
	}

	h.datachannel <- HttpApplicationHandlerData{
		Model: &HttpApplicationHandlerDataModel{
			Name:     model.Name(),
			State:    common.ModelStateToString(state),
			Trained:  trained,
			Detected: detected,
		},
	}
}

func (h *HttpApplicationHandler) handlePage(path string, w http.ResponseWriter) error {

	data, err := utils.Content(h.options.Page)
	if err != nil {
		return err
	}
	pageTemplate, err := template.New("application").Parse(string(data))
	if err != nil {
		h.logger.Error("%s: Page %s has error: %s", h.Name(), h.options.Page, err)
		return err
	}

	type tpl struct {
		WebsocketPath string
		ActivePath    string
		ListPath      string
		HistoryPath   string
	}

	websocketPath, _ := url.JoinPath(path, HttpApplicationHandlerWebsocketPath)
	activePath, _ := url.JoinPath(path, HttpApplicationHandlerActivePath)
	listPath, _ := url.JoinPath(path, HttpApplicationHandlerListPath)
	historyPath, _ := url.JoinPath(path, HttpApplicationHandlerHistoryPath)

	return pageTemplate.Execute(w, &tpl{
		WebsocketPath: websocketPath,
		ActivePath:    activePath,
		ListPath:      listPath,
		HistoryPath:   historyPath,
	})
}

func (h *HttpApplicationHandler) handleWebsocket(w http.ResponseWriter, r *http.Request) error {

	ws, err := h.wsUpgrader.Upgrade(w, r, nil)
	if err != nil {
		return nil
	}
	defer ws.Close()

	h.wsMutex.Lock()
	h.wsClients[ws] = nil
	h.wsMutex.Unlock()

	name := h.Name()

	for {
		_, msg, err := ws.ReadMessage()
		if err != nil {

			h.wsMutex.Lock()
			delete(h.wsClients, ws)
			h.wsMutex.Unlock()

			break
		}

		var payload struct {
			Type        string `json:"type"`
			Application string `json:"application"`
		}
		err = json.Unmarshal(msg, &payload)
		if err != nil {
			h.logger.Error("%s: Cannot unmarshal message: %s, error: %s", name, msg, err)
			break
		}
		if payload.Type == "filter" && !utils.IsEmpty(payload.Application) {
			h.wsMutex.Lock()

			search := payload.Application
			index := strings.Index(search, ".*")
			if index == -1 {
				search = fmt.Sprintf(".*%s", search)
			}
			re, err := regexp.Compile(search)
			if err == nil {
				h.wsClients[ws] = re
			}
			h.wsMutex.Unlock()
		}
	}
	return nil
}

func (h *HttpApplicationHandler) handleActive(w http.ResponseWriter) error {

	h.listMutex.Lock()
	defer h.listMutex.Unlock()

	w.Header().Set("Content-Type", "application/json")

	type response struct {
		Active string `json:"active"`
	}

	data, err := json.Marshal(&response{
		Active: "",
	})
	if err != nil {
		return err
	}
	_, err = w.Write(data)
	return err
}

func (h *HttpApplicationHandler) handleList(w http.ResponseWriter) error {

	h.listMutex.Lock()
	defer h.listMutex.Unlock()

	w.Header().Set("Content-Type", "application/json")

	type response struct {
		Applications map[string]*HttpApplicationInfo `json:"applications"`
	}

	data, err := json.Marshal(&response{
		Applications: h.listMap,
	})
	if err != nil {
		return err
	}
	_, err = w.Write(data)
	return err
}

func (h *HttpApplicationHandler) handleHistory(w http.ResponseWriter, r *http.Request) error {

	h.historyMutex.Lock()
	defer h.historyMutex.Unlock()

	name := h.Name()

	err := r.ParseForm()
	if err != nil {
		http.Error(w, fmt.Sprintf("%s: Could not parse form: %v", name, err), http.StatusInternalServerError)
		return err
	}

	w.Header().Set("Content-Type", "application/json")

	application := r.Form.Get("application")
	period := r.Form.Get("period")

	response := []*HttpApplicationHandlerData{}

	if !utils.IsEmpty(application) {

		search := application
		index := strings.Index(search, ".*")
		if index == -1 {
			search = fmt.Sprintf(".*%s", search)
		}
		re, err := regexp.Compile(search)
		if err == nil {

			duration := time.Duration(0)
			if !utils.IsEmpty(period) {
				p, err := strconv.Atoi(period)
				if err == nil {
					duration = time.Duration(p) * time.Second
				}
			}

			minT := time.Now().UTC().Add(-duration)
			minS := common.TimeToStamp(minT)

			for k, v := range h.historyMap {

				if !re.MatchString(k) {
					continue
				}

				for s, d := range v {
					if duration > 0 && s < minS {
						continue
					}
					response = append(response, d)
				}
			}
		}
	}

	data, err := json.Marshal(response)
	if err != nil {
		return err
	}
	_, err = w.Write(data)
	return err
}

func (h *HttpApplicationHandler) HandleHttpRequest(path string, w http.ResponseWriter, r *http.Request) error {

	u := r.URL
	if u == nil {
		return h.handlePage(path, w)
	}

	rest, found := strings.CutPrefix(u.Path, path)
	if !found {
		return h.handlePage(path, w)
	}
	if !strings.HasPrefix(rest, "/") {
		rest = "/" + rest
	}

	switch rest {
	case HttpApplicationHandlerWebsocketPath:
		return h.handleWebsocket(w, r)
	case HttpApplicationHandlerActivePath:
		return h.handleActive(w)
	case HttpApplicationHandlerListPath:
		return h.handleList(w)
	case HttpApplicationHandlerHistoryPath:
		return h.handleHistory(w, r)
	default:
		return h.handlePage(path, w)
	}
}

func NewHttpApplicationHandler(options HttpApplicationHandlerOptions, observability *common.Observability) *HttpApplicationHandler {

	logger := observability.Logs()

	h := &HttpApplicationHandler{
		options: options,
		logger:  logger,
	}

	name := h.Name()

	if utils.IsEmpty(options.Page) {
		logger.Debug("%s: Page is not defined.", name)
		return nil
	}

	var reIdents *regexp.Regexp
	if !utils.IsEmpty(options.Idents) {
		re, err := regexp.Compile(options.Idents)
		if err != nil {
			logger.Error("%s: Idents is wrong, error: %s", name, err)
		}
		reIdents = re
	}

	historyDuration := time.Duration(0)
	if !utils.IsEmpty(options.History) {
		d, err := common.ParseDuration(options.History)
		if err != nil {
			logger.Error("%s: History duration is wrong, error: %s", name, err)
		} else {
			historyDuration = d
		}
	}

	return &HttpApplicationHandler{
		options:       options,
		observability: observability,
		logger:        observability.Logs(),
		meter:         observability.Metrics(),

		//
		wsClients: make(map[*websocket.Conn]*regexp.Regexp),
		wsUpgrader: websocket.Upgrader{
			CheckOrigin: func(r *http.Request) bool { return true },
		},
		//
		listMap:         make(map[string]*HttpApplicationInfo),
		historyMap:      make(map[string]map[common.Stamp]*HttpApplicationHandlerData),
		historyDuration: historyDuration,
		datachannel:     make(chan HttpApplicationHandlerData),
		reIdents:        reIdents,
	}
}
