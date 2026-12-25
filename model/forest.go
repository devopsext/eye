package model

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/devopsext/eye/common"
	"github.com/devopsext/eye/forest"
	sreCommon "github.com/devopsext/sre/common"
	"github.com/devopsext/utils"
	iforest "github.com/e-XpertSolutions/go-iforest/v2/iforest"
	"github.com/jellydator/ttlcache/v3"
	"golang.org/x/sync/errgroup"
)

type ForestModelOptions struct {
	Enabled    bool
	Filter     []string // filter by apps and hosts
	Dimensions []string

	EngineTTL string

	DetectTTL         string
	DetectCategories  string
	DetectImpacts     string
	DetectScore       int
	DetectConcurrency int

	TrainConcurrency int

	DegradationMass float64

	ApplicationOptions forest.ApplicationEngineOptions
	HostOptions        forest.HostEngineOptions
}

type ForestModelData struct {
	logger      sreCommon.Logger
	name        string
	path        string
	concurrency int
	mass        float64
	false       float64
	items       *ttlcache.Cache[common.Hash, *iforest.Forest]
}

type ForestModelHostFrame struct {
	hash    common.Hash
	ident   string
	frame   *forest.HostFrame
	points  *forest.HostFramePoints
	verdict *forest.HostCaseVerdict
}

type ForestModelApplicationFrame struct {
	hash     common.Hash
	ident    string
	frame    *forest.ApplicationFrame
	points   *forest.ApplicationFramePoints
	hosts    []*ForestModelHostFrame
	backends []string
	verdict  *forest.ApplicationCaseVerdict
}

/*type ForestModelDetection struct {
	hash  common.Hash
	frame common.ModelFrame
	begin common.Stamp
	end   common.Stamp
	deps  *common.Dependencies
}

type ForestModelDetections struct {
	mu    sync.Mutex
	items *ttlcache.Cache[common.Hash, *ForestModelDetection]
}*/

type ForestModelEngine interface {
	Name() string
	Ready() bool
}

type ForestModel struct {
	options       ForestModelOptions
	observability *common.Observability
	logger        sreCommon.Logger

	issues    common.DataSourceIssues
	appCases  *forest.ApplicationCases
	hostCases *forest.HostCases

	engines *ttlcache.Cache[common.Hash, ForestModelEngine]
	//detections *ForestModelDetections
	categories []common.CaseCategory
	impacts    []common.CaseImpact
	minScore   int
	trains     sync.Map
	// status
	anomalies atomic.Int64
}

const (
	ForestModelTreesNumber     = 100
	ForestModelSubsampleSize   = 256
	ForestModelOutlierRatio    = 0.01
	ForestModelKindAll         = "all"
	ForestModelKindUnknown     = "unknown"
	ForestModelKindApplication = "application"
	ForestModelKindHost        = "host"
	ForestModelKindBackend     = "backend"
)

type ForestModelFileData struct {
	Data  [][]float64
	Times []common.Stamp
}

// ForestModelApplicationFrame

func (af *ForestModelApplicationFrame) begin() common.Stamp {
	if af.frame == nil {
		return common.Stamp(0)
	}
	return af.frame.Begin()
}

func (af *ForestModelApplicationFrame) end() common.Stamp {
	if af.frame == nil {
		return common.Stamp(0)
	}
	return af.frame.End()
}

func (af *ForestModelApplicationFrame) IsEmpty() bool {
	if af.frame == nil || af.points == nil {
		return true
	}
	return af.points.IsEmpty()
}

func (af *ForestModelApplicationFrame) Timestamp() time.Time {
	if af.frame == nil {
		return time.Now()
	}
	return common.StampToTime(af.frame.Stamp())
}

func (af *ForestModelApplicationFrame) Hash() common.Hash {
	return af.hash
}

func (af *ForestModelApplicationFrame) Ident() string {
	return af.ident
}

func (af *ForestModelApplicationFrame) Name() string {
	if af.frame == nil {
		return ""
	}
	return af.frame.Name()
}

func (af *ForestModelApplicationFrame) Kind() string {
	if af.frame == nil {
		return ""
	}
	return af.frame.Kind()
}

func (af *ForestModelApplicationFrame) Dimension() string {
	if af.frame == nil {
		return ""
	}
	return af.frame.Dimension()
}

func (af *ForestModelApplicationFrame) Verdict() common.ModelVerdict {
	return af.verdict
}

func (af *ForestModelApplicationFrame) InRequests() common.ModelDataPoint {
	if af.points == nil {
		return nil
	}
	return af.points.InRequets()
}

func (af *ForestModelApplicationFrame) InThroughput() common.ModelDataPoint {
	if af.points == nil {
		return nil
	}
	return af.points.InThroughput()
}

func (af *ForestModelApplicationFrame) InLatency() common.ModelDataPoint {
	if af.points == nil {
		return nil
	}
	return af.points.InLatency()
}

func (af *ForestModelApplicationFrame) InErrors() common.ModelDataPoint {
	if af.points == nil {
		return nil
	}
	return af.points.InErrors()
}

func (af *ForestModelApplicationFrame) OutRequests() common.ModelDataPoint {
	if af.points == nil {
		return nil
	}
	return af.points.OutRequets()
}

func (af *ForestModelApplicationFrame) OutThroughput() common.ModelDataPoint {
	if af.points == nil {
		return nil
	}
	return af.points.OutThroughput()
}

func (af *ForestModelApplicationFrame) OutLatency() common.ModelDataPoint {
	if af.points == nil {
		return nil
	}
	return af.points.OutLatency()
}

func (af *ForestModelApplicationFrame) OutErrors() common.ModelDataPoint {
	if af.points == nil {
		return nil
	}
	return af.points.OutErrors()
}

func (af *ForestModelApplicationFrame) CPU() common.ModelDataPoint {
	if af.points == nil {
		return nil
	}
	return af.points.CPU()
}

func (af *ForestModelApplicationFrame) Memory() common.ModelDataPoint {
	if af.points == nil {
		return nil
	}
	return af.points.Memory()
}

func (af *ForestModelApplicationFrame) Hosts() []common.ModelHostFrame {

	r := []common.ModelHostFrame{}
	for _, h := range af.hosts {
		r = append(r, h)
	}
	return r
}

/*func (af *ForestModelApplicationFrame) Backends() []common.ModelApplicationFrame {

	r := []common.ModelApplicationFrame{}
	for _, h := range af.backends {
		r = append(r, h)
	}
	return r
}*/

// ForestModelHostFrame

func (hf *ForestModelHostFrame) begin() common.Stamp {
	if hf.frame == nil {
		return common.Stamp(0)
	}
	return hf.frame.Begin()
}

func (hf *ForestModelHostFrame) end() common.Stamp {
	if hf.frame == nil {
		return common.Stamp(0)
	}
	return hf.frame.End()
}

func (hf *ForestModelHostFrame) IsEmpty() bool {
	if hf.points == nil {
		return true
	}
	return hf.points.IsEmpty()
}

func (hf *ForestModelHostFrame) Hash() common.Hash {
	return hf.hash
}

func (hf *ForestModelHostFrame) Ident() string {
	return hf.ident
}

func (hf *ForestModelHostFrame) Timestamp() time.Time {
	if hf.frame == nil {
		return time.Now()
	}
	return common.StampToTime(hf.frame.Stamp())
}

func (hf *ForestModelHostFrame) Name() string {
	if hf.frame == nil {
		return ""
	}
	return hf.frame.Name()
}

func (hf *ForestModelHostFrame) Verdict() common.ModelVerdict {
	return hf.verdict
}

func (hf *ForestModelHostFrame) CPU() common.ModelDataPoint {
	if hf.points == nil {
		return nil
	}
	return hf.points.CPU()
}

func (hf *ForestModelHostFrame) Memory() common.ModelDataPoint {
	if hf.points == nil {
		return nil
	}
	return hf.points.Memory()
}

// ForestModelDetection

/*
func (fd *ForestModelDetection) Begin() common.Stamp {
	return fd.begin
}

func (fd *ForestModelDetection) End() common.Stamp {
	return fd.begin
}

func (fd *ForestModelDetection) verdict() common.ModelVerdict {
	if utils.IsEmpty(fd.frame) {
		return nil
	}
	verdict := fd.frame.Verdict()
	if utils.IsEmpty(verdict) {
		return verdict
	}
	return nil
}

func (fd *ForestModelDetection) category() common.CaseCategory {
	verdict := fd.verdict()
	if !utils.IsEmpty(verdict) {
		return verdict.Category()
	}
	return common.CaseCategoryUnknown
}

func (fd *ForestModelDetection) impact() common.CaseImpact {
	verdict := fd.verdict()
	if !utils.IsEmpty(verdict) {
		return verdict.Impact()
	}
	return common.CaseImpactUnknown
}

func (fd *ForestModelDetection) score() int {
	verdict := fd.verdict()
	if !utils.IsEmpty(verdict) {
		return verdict.Score()
	}
	return -1
}

func (fd *ForestModelDetection) eligible(categories []common.CaseCategory, impacts []common.CaseImpact, minScore int) bool {

	return slices.Contains(categories, fd.category()) &&
		slices.Contains(impacts, fd.impact()) &&
		minScore <= fd.score()
}

func NewForestModelDetection(hash common.Hash, frame common.ModelFrame, min, max common.Stamp, deps *common.Dependencies) *ForestModelDetection {

	return &ForestModelDetection{
		hash:  hash,
		frame: frame,
		begin: min,
		end:   max,
		deps:  deps,
	}
}
*/
// ForestModelDetections
/*
func (fd *ForestModelDetections) anomalies() []common.ModelAnomaly {

	fd.mu.Lock()
	defer fd.mu.Unlock()

	r := []common.ModelAnomaly{}
	fd.items.Range(func(item *ttlcache.Item[common.Hash, *ForestModelDetection]) bool {

		d := item.Value()
		if d == nil {
			return true
		}
		if d.verdict == nil {
			return true
		}

		if !(slices.Contains(categories, d.verdict.Category()) &&
			slices.Contains(impacts, d.verdict.Impact())) {
			return true
		}

		r = append(r, d)
		return true
	})
	return r
}

func (fd *ForestModelDetections) Items() map[common.Hash]*ForestModelDetection {

	fd.mu.Lock()
	defer fd.mu.Unlock()

	r := make(map[common.Hash]*ForestModelDetection)
	fd.items.Range(func(item *ttlcache.Item[common.Hash, *ForestModelDetection]) bool {

		d := item.Value()
		if d == nil {
			return true
		}
		r[item.Key()] = d
		return true
	})
	return r
}

func (fd *ForestModelDetections) unsafeFind(hash common.Hash, min, max common.Stamp) *ForestModelDetection {

	item := fd.items.Get(hash)
	if item != nil {
		d := item.Value()
		if d != nil && d.Begin() <= min {
			return d
		}
	}

	var found *ForestModelDetection

	fd.items.Range(func(item *ttlcache.Item[common.Hash, *ForestModelDetection]) bool {

		d := item.Value()
		if d == nil {
			return true
		}

		if d.deps != nil && d.deps.Contains(hash) {
			found = d
			return false
		}
		return true
	})

	return found
}

func (fd *ForestModelDetections) Find(hash common.Hash, min, max common.Stamp) *ForestModelDetection {

	fd.mu.Lock()
	defer fd.mu.Unlock()

	return fd.unsafeFind(hash, min, max)
}

func (fd *ForestModelDetections) AddOrUpdate(hash common.Hash, frame common.ModelFrame, min, max common.Stamp, deps *common.Dependencies) (*ForestModelDetection, bool) {

	fd.mu.Lock()
	defer fd.mu.Unlock()

	exists := true

	d := fd.unsafeFind(hash, min, max)
	if d == nil {
		d = NewForestModelDetection(hash, frame, min, max, deps)
		exists = false
	} else {
		if d.begin > min {
			d.begin = min
		}
		if d.end < max {
			d.end = max
		}
		if d.begin > d.end {
			old := d.end
			d.end = d.begin
			d.begin = old
		}
		if deps != nil && d.deps != nil {
			for h, child := range deps.Items() {
				d.deps.AddOrUpdate(h, child)
			}
		}
	}
	fd.items.Set(d.hash, d, ttlcache.DefaultTTL)
	return d, exists
}

func (fd *ForestModelDetections) Size() int {
	return fd.items.Len()
}

func NewForestModelDetections(ttl time.Duration) *ForestModelDetections {

	fd := &ForestModelDetections{}
	fd.items = ttlcache.New(
		ttlcache.WithTTL[common.Hash, *ForestModelDetection](ttl),
	)
	return fd
}
*/

// ForestModel

func (fm *ForestModel) Name() string {
	return "ForestModel"
}

func (fm *ForestModel) Enabled() bool {
	return fm.options.Enabled
}

func (fm *ForestModel) findHashes(names *common.Names, filter []string) []common.Hash {

	r := []common.Hash{}

	for _, name := range filter {

		name := strings.TrimSpace(name)
		if utils.IsEmpty(name) {
			continue
		}

		hash := names.FindByName(name)
		if hash == common.Hash(0) {

			hashes := names.FindByRegex(name)
			if len(hashes) == 0 {
				continue
			}
			for _, h := range hashes {
				if slices.Contains(r, h) {
					continue
				}
				r = append(r, h)
			}

		} else {
			if slices.Contains(r, hash) {
				continue
			}
			r = append(r, hash)
		}
	}
	return r
}

func (fm *ForestModel) prepare(data common.DataSourceData, filter []common.Hash,
	appFrames map[string]map[string]map[common.Hash][]*forest.ApplicationFrame, hostFrames map[common.Hash]forest.HostFrames,
	skipIssues bool) {

	names := data.Names()
	hosts := data.Hosts()
	attributes := data.Attributes()
	measurements := data.Measurements()
	filterExists := len(filter) > 0

	var issues common.DataSourceIssues
	if !skipIssues {
		issues = fm.issues.Reduce(filter, data.Names(), data.Limits())
	}

	addHostFrame := func(name string, hash common.Hash, stamp common.Stamp, hs *common.HostSignal) {

		frame := forest.NewHostFrame(name, stamp, hs)
		if frame != nil && frame.Valid() {
			hostFrames[hash] = append(hostFrames[hash], frame)
		}
	}

	addAppFrame := func(name string, hash common.Hash, stamp common.Stamp, as *common.ApplicationSignal, kind, dimension string, hosts []common.Hash) {

		frame := forest.NewApplicationFrame(name, stamp, as, kind, dimension, hosts)
		if frame != nil && frame.Valid() {

			dims, ok := appFrames[kind]
			if !ok {
				dims = make(map[string]map[common.Hash][]*forest.ApplicationFrame)
				frames := make(map[common.Hash][]*forest.ApplicationFrame)
				frames[hash] = []*forest.ApplicationFrame{frame}
				dims[dimension] = frames
			} else {
				frames, ok := dims[dimension]
				if !ok {
					frames = make(map[common.Hash][]*forest.ApplicationFrame)
					frames[hash] = []*forest.ApplicationFrame{frame}
				} else {
					arr, ok := frames[hash]
					if !ok {
						arr = []*forest.ApplicationFrame{}
					}
					arr = append(arr, frame)
					frames[hash] = arr
				}
				dims[dimension] = frames
			}
			appFrames[kind] = dims
		}
	}

	hostsByDimension := func(stamp common.Stamp, hashes []common.Hash, dimension string) map[string][]common.Hash {

		m := make(map[string][]common.Hash)

		for _, hash := range hashes {

			host := hosts.Find(stamp, hash)
			if host == nil {
				continue
			}

			value, found := host.LabelValue(attributes, dimension)
			if !found {
				value = ForestModelKindUnknown
			}

			arr, ok := m[value]
			if !ok {
				arr = []common.Hash{}
			}
			if !slices.Contains(arr, hash) {
				arr = append(arr, hash)
			}
			m[value] = arr
		}
		return m
	}

	processAppSignal := func(name string, hash common.Hash, stamp common.Stamp, as *common.ApplicationSignal) {

		hashes := as.Hosts()

		if len(fm.options.Dimensions) == 0 {
			addAppFrame(name, hash, stamp, as, ForestModelKindAll, "", hashes)
			return
		}

		for _, kind := range fm.options.Dimensions {
			if utils.IsEmpty(kind) {
				continue
			}
			m := hostsByDimension(stamp, hashes, kind)
			for dim, hsts := range m {
				addAppFrame(name, hash, stamp, as, kind, dim, hsts)
			}
		}
	}

	for hash, signals := range measurements.Items() {
		for stamp, signal := range signals {

			if filterExists && !signal.ContainsAny(filter) {
				continue
			}

			// exclude issues
			if !utils.IsEmpty(issues) && issues.Exists(hash, stamp) {
				continue
			}

			hs := signal.AsHostSignal()
			if hs != nil {
				name := names.FindByHash(hash)
				addHostFrame(name, hash, stamp, hs)
			}

			as := signal.AsApplicationSignal()
			if as != nil {
				name := names.FindByHash(hash)
				processAppSignal(name, hash, stamp, as)
			}
		}
	}
}

func (fm *ForestModel) appTrain(data common.DataSourceData, ident string, hash common.Hash, frames []*forest.ApplicationFrame) (*forest.ApplicationEngine, error) {

	names := data.Names()
	engine := forest.NewApplicationEngine(ident, hash, &fm.options.ApplicationOptions, fm.observability)
	err := engine.LoadData(names)
	if err != nil {
		fm.logger.Error("%s: App load data %s (%d) error: %s", fm.Name(), ident, hash, err)
		return engine, err
	}
	err = engine.Train(frames, data.Limits())
	if err != nil {
		fm.logger.Error("%s: App train %s (%d) error: %s", fm.Name(), ident, hash, err)
		return engine, err
	}
	err = engine.Save(names)
	if err != nil {
		fm.logger.Error("%s: App save %s (%d) error: %s", fm.Name(), ident, hash, err)
		return engine, err
	}
	fm.trains.Delete(hash)
	if engine.Ready() {
		fm.engines.Set(hash, engine, ttlcache.DefaultTTL)
	} else {
		fm.logger.Debug("%s: App not ready %s (%d)", fm.Name(), ident, hash)
	}
	return engine, nil
}

func (fm *ForestModel) hostTrain(data common.DataSourceData, ident string, hash common.Hash, frames forest.HostFrames) error {

	engine := forest.NewHostEngine(ident, hash, &fm.options.HostOptions, fm.observability)
	err := engine.LoadData()
	if err != nil {
		fm.logger.Error("%s: Host load data %s (%d) error: %s", fm.Name(), ident, hash, err)
		return err
	}
	err = engine.Train(frames, data.Limits())
	if err != nil {
		fm.logger.Error("%s: Host train %s (%d) error: %s", fm.Name(), ident, hash, err)
		return err
	}
	err = engine.Save()
	if err != nil {
		fm.logger.Error("%s: Host save %s (%d) error: %s", fm.Name(), ident, hash, err)
		return err
	}
	fm.trains.Delete(hash)
	if engine.Ready() {
		fm.engines.Set(hash, engine, ttlcache.DefaultTTL)
	} else {
		fm.logger.Debug("%s: Host not ready %s (%d)", fm.Name(), ident, hash)
	}
	return nil
}

func (fm *ForestModel) train(data common.DataSourceData) ([]common.Hash, error) {

	hs := []common.Hash{}

	names := data.Names()
	hashes := fm.findHashes(data.Names(), fm.options.Filter)
	appFrames := make(map[string]map[string]map[common.Hash][]*forest.ApplicationFrame)
	hostFrames := make(map[common.Hash]forest.HostFrames)

	fm.prepare(data, hashes, appFrames, hostFrames, false)

	length := len(appFrames) + len(hostFrames)
	if length == 0 {
		return hs, nil
	}

	gr := &errgroup.Group{}
	gr.SetLimit(fm.options.TrainConcurrency)
	errs := make(chan error, length)

	// run hosts engine
	for hash, frames := range hostFrames {

		gr.Go(func() error {

			name := names.FindByHash(hash)

			// check existence
			if _, exists := fm.trains.LoadOrStore(hash, true); exists {
				fm.logger.Debug("%s: Host training exists %s (%d). Skipped", fm.Name(), name, hash)
				return nil
			}

			when := time.Now()

			err := fm.hostTrain(data, name, hash, frames)
			if err != nil {
				errs <- err
			}
			fm.logger.Debug("%s: Host training %s (%d) spent %s", fm.Name(), name, hash, time.Since(when))
			return nil
		})
	}

	// run apps engine
	for kind, dims := range appFrames {
		for dim, hashes := range dims {
			for hash, frames := range hashes {

				gr.Go(func() error {

					name := names.FindByHash(hash)
					ident := fmt.Sprintf("%s/%s/%s", kind, dim, name)
					hash := names.AddOrUpdate(ident)

					// check existence
					if _, exists := fm.trains.LoadOrStore(hash, true); exists {
						fm.logger.Debug("%s: App training exists %s (%d). Skipped", fm.Name(), ident, hash)
						return nil
					}

					when := time.Now()

					engine, err := fm.appTrain(data, ident, hash, frames)
					if err != nil {
						errs <- err
					}
					hnames := " "
					if engine != nil {
						hosts := engine.Hosts()
						if len(hosts) > 0 {
							hostNames := names.FindByHashes(hosts)
							hnames = fmt.Sprintf(" hosts %s ", hostNames)
						}
					}
					fm.logger.Debug("%s: App training %s (%d)%sspent %s", fm.Name(), ident, hash, hnames, time.Since(when))
					return nil
				})
			}
		}
	}

	gr.Wait()
	close(errs)

	all := []error{}
	for e := range errs {
		all = append(all, e)
	}

	fm.engines.Range(func(item *ttlcache.Item[common.Hash, ForestModelEngine]) bool {

		if item == nil {
			return true
		}
		hs = append(hs, item.Key())
		return true
	})

	return hs, errors.Join(all...)
}

func (fm *ForestModel) Train(data common.DataSourceData) ([]common.Hash, error) {

	hs := []common.Hash{}
	if !fm.options.Enabled {
		return hs, nil
	}

	if utils.IsEmpty(data) {
		return hs, nil
	}

	when := time.Now()
	name := fm.Name()

	limits := data.Limits()
	t1 := common.StampToTime(limits.First())
	t2 := common.StampToTime(limits.Last())

	fm.logger.Info("%s: Training from %v to %s ...", name, t1, t2)

	hs, err := fm.train(data)
	if err != nil {
		fm.logger.Error("%s: Training failed in %s error %s", name, time.Since(when), err)
		return hs, err
	}
	fm.logger.Info("%s: Training successful in %s", name, time.Since(when))
	return hs, nil
}

func (fm *ForestModel) hostDetect(ident string, hash common.Hash, frames forest.HostFrames) (*ForestModelHostFrame, error) {

	var engine *forest.HostEngine

	item := fm.engines.Get(hash)
	if item != nil {
		val := item.Value()
		if !utils.IsEmpty(val) {
			e, ok := val.(*forest.HostEngine)
			if !ok {
				return nil, nil
			}
			engine = e
		}
	}

	if engine == nil {
		fm.logger.Debug("%s: Host engine not found %s (%d). Initializing...", fm.Name(), ident, hash)
		engine = forest.NewHostEngine(ident, hash, &fm.options.HostOptions, fm.observability)
		err := engine.LoadForest()
		if err != nil {
			return nil, err
		}
		if engine.Ready() {
			fm.engines.Set(hash, engine, ttlcache.DefaultTTL)
		}
	}

	hostFrame := engine.Consolidate(frames)
	if hostFrame == nil {
		return nil, nil
	}

	if !engine.Ready() {
		fm.logger.Debug("%s: Host not ready %s (%d)", fm.Name(), ident, hash)
		return nil, nil
	}

	stamp := hostFrame.Stamp()
	if !engine.Exists(stamp) {
		fm.logger.Debug("%s: Host doesn't exist %s (%d) on %v", fm.Name(), ident, hash, common.StampToTime(stamp))
		return nil, nil
	}

	hostPoints, hostVerdict := engine.Diagnose(hostFrame, fm.hostCases)
	if hostPoints == nil {
		return nil, nil
	}

	modelHostFrame := &ForestModelHostFrame{
		hash:    hash,
		ident:   ident,
		frame:   hostFrame,
		verdict: hostVerdict,
		points:  hostPoints,
	}
	return modelHostFrame, nil
}

func (fm *ForestModel) appDetect(names *common.Names, ident string, hash common.Hash, appFrames []*forest.ApplicationFrame, syncFrames *sync.Map) (*ForestModelApplicationFrame, error) {

	var engine *forest.ApplicationEngine

	item := fm.engines.Get(hash)
	if item != nil {
		val := item.Value()
		if !utils.IsEmpty(val) {
			e, ok := val.(*forest.ApplicationEngine)
			if !ok {
				return nil, nil
			}
			engine = e
		}
	}

	if engine == nil {
		fm.logger.Debug("%s: App engine not found %s (%d). Initializing...", fm.Name(), ident, hash)
		engine = forest.NewApplicationEngine(ident, hash, &fm.options.ApplicationOptions, fm.observability)
		err := engine.LoadForest(names)
		if err != nil {
			return nil, err
		}
		if engine.Ready() {
			fm.engines.Set(hash, engine, ttlcache.DefaultTTL)
		}
	}

	appFrame := engine.Consolidate(appFrames)
	if appFrame == nil {
		return nil, nil
	}

	if !engine.Ready() {
		fm.logger.Debug("%s: App not ready %s (%d)", fm.Name(), ident, hash)
		return nil, nil
	}

	stamp := appFrame.Stamp()
	if !engine.Exists(stamp) {
		fm.logger.Debug("%s: App doesn't exist %s (%d) on %v", fm.Name(), ident, hash, common.StampToTime(stamp))
		return nil, nil
	}

	appPoints, appVerdict := engine.Diagnose(appFrame, fm.appCases)
	if appPoints == nil {
		return nil, nil
	}

	modelAppFrame := &ForestModelApplicationFrame{
		hash:    hash,
		ident:   ident,
		frame:   appFrame,
		verdict: appVerdict,
		points:  appPoints,
	}

	if appPoints != nil && syncFrames != nil {

		syncFrames.Range(func(key, value any) bool {
			hash := key.(common.Hash)
			hostFrame, ok := value.(*ForestModelHostFrame)
			if ok && slices.Contains(appFrame.Hosts(), hash) {
				modelAppFrame.hosts = append(modelAppFrame.hosts, hostFrame)
			}
			return true
		})
	}
	return modelAppFrame, nil
}

func (fm *ForestModel) verdictEligible(verdict common.ModelVerdict) bool {

	if utils.IsEmpty(verdict) {
		return false
	}
	category := verdict.Category()
	impact := verdict.Impact()
	score := verdict.Score()

	return slices.Contains(fm.categories, category) &&
		slices.Contains(fm.impacts, impact) &&
		fm.minScore <= score
}

type ForestModelApplicationDegradations struct {
	Frames []*ForestModelApplicationFrame
	Total  int
}

func (fm *ForestModel) findAppDegradationsByKind(kind string, allFrames []*ForestModelApplicationFrame) map[string]*ForestModelApplicationDegradations {

	dims := make(map[string]*ForestModelApplicationDegradations)

	for _, frame := range allFrames {
		if frame.Kind() != kind {
			continue
		}

		dim := frame.Dimension()
		ds, ok := dims[dim]
		if !ok {
			ds = &ForestModelApplicationDegradations{}
		}
		ds.Total = ds.Total + 1
		dims[dim] = ds

		if !fm.verdictEligible(frame.verdict) {
			continue
		}
		ds.Frames = append(ds.Frames, frame)
	}
	return dims
}

type ForestModelDegradationHostScope struct {
	Name    string
	Verdict *forest.HostCaseVerdict
}

type ForestModelDegradationHostScopes []*ForestModelDegradationHostScope

type ForestModelDegradationApplicationScope struct {
	Name     string
	Verdict  *forest.ApplicationCaseVerdict
	Hosts    map[string]*ForestModelDegradationHostScope
	Backends []string
}

type ForestModelDegradationScopeIdent struct {
	Kind         string
	Dimension    string
	Applications map[string]*ForestModelDegradationApplicationScope
}

type ForestModelDegradationScopeIdents []*ForestModelDegradationScopeIdent

type ForestModelDegradationScope struct {
	Mass    bool
	Found   int
	Total   int
	Ident   *ForestModelDegradationScopeIdent
	Similar ForestModelDegradationScopeIdents
}

type ForestModelDegradationScopes []*ForestModelDegradationScope

func (ds *ForestModelDegradationScope) Ratio() float64 {
	if ds.Total == 0 {
		return 0
	}
	return float64((ds.Found * 100) / ds.Total)
}

func (ds *ForestModelDegradationScope) SimilarApplications() []string {
	apps := []string{}
	for _, ident := range ds.Similar {
		if ident.Applications == nil {
			continue
		}
		for appName := range ident.Applications {
			apps = append(apps, appName)
		}
	}
	return common.Unique(apps)
}

func (ds *ForestModelDegradationScope) Applications() []string {
	return slices.Collect(maps.Keys(ds.Ident.Applications))
}

func (ds *ForestModelDegradationScope) ApplicationScores() map[string]int {
	r := make(map[string]int)
	for name, _ := range ds.Ident.Applications {
		r[name] = 0
	}
	return r
}

func (ds *ForestModelDegradationScope) Backends() []string {

	r := []string{}
	for _, app := range ds.Ident.Applications {
		r = append(r, app.Backends...)
	}
	return common.Unique(r)
}

func (ds *ForestModelDegradationScope) BackendScores() map[string]int {

	r := make(map[string]int)
	for _, app := range ds.Ident.Applications {
		for _, backend := range app.Backends {
			score, ok := r[backend]
			if !ok {
				r[backend] = 0
			}
			r[backend] = score + 1
		}
	}
	return r
}

func (ds *ForestModelDegradationScope) Hosts() []string {

	r := []string{}
	for _, app := range ds.Ident.Applications {
		hosts := slices.Collect(maps.Keys(app.Hosts))
		r = append(r, hosts...)
	}
	return common.Unique(r)
}

func (ds *ForestModelDegradationScope) HostScores() map[string]int {

	r := make(map[string]int)
	for _, app := range ds.Ident.Applications {
		hosts := slices.Collect(maps.Keys(app.Hosts))
		for _, host := range hosts {
			score, ok := r[host]
			if !ok {
				r[host] = 0
			}
			r[host] = score + 1
		}
	}
	return r
}

func (fm *ForestModel) findScopeIdentByDimension(kind, dimension string, idents []*ForestModelDegradationScopeIdent) *ForestModelDegradationScopeIdent {

	for _, ident := range idents {
		if (ident.Kind == kind) && (ident.Dimension == dimension) {
			return ident
		}
	}
	return nil
}

func (fm *ForestModel) findScopeByDimension(kind, dimension string, scopes []*ForestModelDegradationScope) *ForestModelDegradationScope {

	for _, scope := range scopes {
		if (scope.Ident.Kind == kind) && (scope.Ident.Dimension == dimension) {
			return scope
		}
		if len(scope.Similar) == 0 {
			continue
		}
		ident := fm.findScopeIdentByDimension(kind, dimension, scope.Similar)
		if ident != nil {
			return scope
		}
	}
	return nil
}

func (fm *ForestModel) setDegradationScopeByDimension(dimensions []string,
	parentScope *ForestModelDegradationScope, parentIdent *ForestModelDegradationScopeIdent,
	allFrames []*ForestModelApplicationFrame, degradationframes []*ForestModelApplicationFrame) {

	getHosts := func(appFrame *ForestModelApplicationFrame) []string {
		r := []string{}
		for _, host := range appFrame.hosts {
			r = append(r, host.Name())
		}
		return common.Unique(r)
	}

	getApplications := func(appFrames []*ForestModelApplicationFrame) map[string]*ForestModelDegradationApplicationScope {

		apps := make(map[string]*ForestModelDegradationApplicationScope)

		for _, appFrame := range appFrames {

			if appFrame.verdict == nil {
				continue
			}

			appName := appFrame.Name()
			app, ok := apps[appName]
			if !ok {
				app = &ForestModelDegradationApplicationScope{
					Name:    appName,
					Verdict: appFrame.verdict,
				}
			} else {
				if app.Verdict.Score() < appFrame.verdict.Score() {
					app.Verdict = appFrame.verdict
				}
			}

			app.Backends = append(app.Backends, appFrame.backends...)
			app.Backends = common.Unique(app.Backends)

			appHosts := app.Hosts
			if appHosts == nil {
				appHosts = make(map[string]*ForestModelDegradationHostScope)
			}

			for _, hostFrame := range appFrame.hosts {
				if hostFrame.verdict == nil {
					continue
				}

				hostName := hostFrame.Name()
				host, ok := appHosts[hostName]
				if !ok {
					host = &ForestModelDegradationHostScope{
						Name:    hostName,
						Verdict: hostFrame.verdict,
					}
				} else {
					if host.Verdict.Score() < hostFrame.verdict.Score() {
						host.Verdict = hostFrame.verdict
					}
				}
				appHosts[hostName] = host
			}
			app.Hosts = appHosts
			apps[appName] = app
		}
		return apps
	}

	getRelated := func(appKeys, hostKeys []string, appFrames []*ForestModelApplicationFrame) []*ForestModelApplicationFrame {

		r := []*ForestModelApplicationFrame{}
		for _, appFrame := range appFrames {

			name := appFrame.Name()
			if !slices.Contains(appKeys, name) {
				continue
			}

			hostExists := false
			hosts := getHosts(appFrame)
			for _, host := range hosts {
				if slices.Contains(hostKeys, host) {
					hostExists = true
					break
				}
			}
			if !hostExists {
				continue
			}
			r = append(r, appFrame)
		}
		return r
	}

	// find applications for the given dimension and kind
	parentIdent.Applications = getApplications(degradationframes)
	appKeys := slices.Collect(maps.Keys(parentIdent.Applications))

	// find all related hosts for the given applications
	hostKeys := []string{}
	for _, app := range parentIdent.Applications {
		for _, host := range app.Hosts {
			hostKeys = append(hostKeys, host.Name)
		}
	}
	hostKeys = common.Unique(hostKeys)

	// find all related frames for the given applications and hosts
	scopeDims := []string{}
	identMapFrames := make(map[*ForestModelDegradationScopeIdent][]*ForestModelApplicationFrame)
	relatedFrames := getRelated(appKeys, hostKeys, allFrames)
	for _, frame := range relatedFrames {

		dim := frame.Dimension()
		if slices.Contains(dimensions, dim) {
			continue
		}

		if !fm.verdictEligible(frame.verdict) {
			continue
		}

		kind := frame.Kind()
		ident := fm.findScopeIdentByDimension(kind, dim, parentScope.Similar)
		if ident == nil {
			ident = &ForestModelDegradationScopeIdent{
				Kind:      kind,
				Dimension: dim,
			}
			parentScope.Similar = append(parentScope.Similar, ident)
			scopeDims = append(scopeDims, dim)
		}

		frames, ok := identMapFrames[ident]
		if !ok {
			frames = []*ForestModelApplicationFrame{}
		}
		frames = append(frames, frame)
		identMapFrames[ident] = frames
	}

	if len(scopeDims) == 0 {
		return
	}
	scopeDims = append(scopeDims, parentIdent.Dimension)
	scopeDims = common.Unique(scopeDims)
	for ident, identFrames := range identMapFrames {
		fm.setDegradationScopeByDimension(scopeDims, parentScope, ident, allFrames, identFrames)
	}
}

// kind => site/rack/server/host/application
type ForestModelAnomalyRootCause struct {
	Kind        string
	Name        string
	Description string
}

type ForestModelAnomaly struct {
	RootCause *ForestModelAnomalyRootCause
	Idents    ForestModelDegradationScopeIdents
}

func NewForestModelAnomaly(kind, name, description string, idents ForestModelDegradationScopeIdents) *ForestModelAnomaly {
	return &ForestModelAnomaly{
		RootCause: &ForestModelAnomalyRootCause{
			Kind:        kind,
			Name:        name,
			Description: description,
		},
		Idents: idents,
	}
}

type ForestModelAnomalies []*ForestModelAnomaly

func (as ForestModelAnomalies) FindByRootCause(rootCause *ForestModelAnomalyRootCause) *ForestModelAnomaly {

	for _, a := range as {
		if a == nil {
			continue
		}
		if a.RootCause == rootCause {
			return a
		}
		if a.RootCause != nil && rootCause != nil &&
			a.RootCause.Kind == rootCause.Kind &&
			a.RootCause.Name == rootCause.Name {
			return a
		}
	}
	return nil
}

func (as ForestModelAnomalies) Have(anomaly *ForestModelAnomaly) bool {
	if slices.Contains(as, anomaly) {
		return true
	}
	a := as.FindByRootCause(anomaly.RootCause)
	return a != nil
}

type ForestModelDegradationApplicationScore struct {
	Application *ForestModelDegradationApplicationScope
	Score       int
	Idents      ForestModelDegradationScopeIdents
}

type ForestModelDegradationApplicationScores []*ForestModelDegradationApplicationScore

type ForestModelDegradationHostScore struct {
	Host   *ForestModelDegradationHostScope
	Score  int
	Idents ForestModelDegradationScopeIdents
}

type ForestModelDegradationHostScores []*ForestModelDegradationHostScore

func (fm *ForestModel) detect(data common.DataSourceData, onFrame common.ModelOnFrame) error {

	dataNames := data.Names()
	dataAttributes := data.Attributes()

	hashes := fm.findHashes(dataNames, fm.options.Filter)
	appFrames := make(map[string]map[string]map[common.Hash][]*forest.ApplicationFrame)
	hostFrames := make(map[common.Hash]forest.HostFrames)

	fm.prepare(data, hashes, appFrames, hostFrames, true)

	length := len(appFrames) + len(hostFrames)
	if length == 0 {
		return nil
	}

	gr := &errgroup.Group{}
	gr.SetLimit(fm.options.DetectConcurrency)
	errs := make(chan error, length)
	syncFrames := &sync.Map{}

	// run host engine
	for hostHash, frames := range hostFrames {

		gr.Go(func() error {

			name := dataNames.FindByHash(hostHash)

			fm.logger.Debug("%s: Host detecting %s (%d)", fm.Name(), name, hostHash)

			// check existence
			if _, ok := fm.trains.Load(hostHash); ok {
				fm.logger.Debug("%s: Host training found %s (%d). Skipped", fm.Name(), name, hostHash)
				return nil
			}

			when := time.Now()

			hostFrame, err := fm.hostDetect(name, hostHash, frames)
			if err != nil {
				errs <- err
				return nil
			}

			if hostFrame != nil {
				syncFrames.Store(hostHash, hostFrame)
				if onFrame != nil && hostFrame.points != nil {
					go onFrame(hostFrame)
				}
			}
			fm.logger.Debug("%s: Host detecting %s (%d) spent %s", fm.Name(), name, hostHash, time.Since(when))
			return nil
		})
	}
	gr.Wait()

	// run apps engine according dimensions (bottom => top)
	for kind, dims := range appFrames {
		for dim, hashes := range dims {
			for appHash, frames := range hashes {

				gr.Go(func() error {

					name := dataNames.FindByHash(appHash)
					ident := fmt.Sprintf("%s/%s/%s", kind, dim, name)
					identHash := dataNames.AddOrUpdate(ident)

					fm.logger.Debug("%s: App detecting %s (%d)", fm.Name(), ident, identHash)

					// check existence
					if _, ok := fm.trains.Load(identHash); ok {
						fm.logger.Debug("%s: App training found %s (%d). Skipped", fm.Name(), ident, identHash)
						return nil
					}

					when := time.Now()

					appFrame, err := fm.appDetect(dataNames, ident, identHash, frames, syncFrames)
					if err != nil {
						errs <- err
						return nil
					}

					hnames := " "
					if appFrame != nil {
						syncFrames.Store(identHash, appFrame)
						if onFrame != nil && appFrame.points != nil {
							go onFrame(appFrame)
						}
						hosts := appFrame.frame.Hosts()
						if len(hosts) > 0 {
							hostNames := dataNames.FindByHashes(hosts)
							hnames = fmt.Sprintf(" hosts %s ", hostNames)
						}
					}
					fm.logger.Debug("%s: App detecting %s (%d)%sspent %s", fm.Name(), ident, identHash, hnames, time.Since(when))
					return nil
				})
			}
		}
	}

	gr.Wait()
	close(errs)

	arr := []error{}
	for e := range errs {
		arr = append(arr, e)
	}
	err := errors.Join(arr...)

	// define a function to get all application frames from syncFrames
	getAppFrames := func(names []string) []*ForestModelApplicationFrame {
		r := []*ForestModelApplicationFrame{}
		syncFrames.Range(func(key, value any) bool {
			appFrame, ok := value.(*ForestModelApplicationFrame)
			if ok {
				if len(names) > 0 && !slices.Contains(names, appFrame.Name()) {
					return true
				}
				r = append(r, appFrame)
			}
			return true
		})
		return r
	}

	// define a function to get all host frames from syncFrames
	/*getHostFrames := func(names []string) []*ForestModelHostFrame {
		r := []*ForestModelHostFrame{}
		syncFrames.Range(func(key, value any) bool {
			hostFrame, ok := value.(*ForestModelHostFrame)
			if ok {
				if len(names) > 0 && !slices.Contains(names, hostFrame.Name()) {
					return true
				}
				r = append(r, hostFrame)
			}
			return true
		})
		return r
	}*/

	// get all application frames from syncFrames
	allAppFrames := getAppFrames([]string{})
	//allHostFrames := getHostFrames([]string{})

	// set backends app frames for each application frame
	for _, appFrame := range allAppFrames {
		outgoings := appFrame.frame.Outgoings()
		if len(outgoings) == 0 {
			continue
		}
		backends := []string{}
		for _, outgoing := range outgoings {
			name := dataAttributes.FindBackend(outgoing)
			if utils.IsEmpty(name) {
				continue
			}
			backends = append(backends, name)
		}
		backends = common.Unique(backends)
		if len(backends) == 0 {
			continue
		}
		appFrame.backends = backends
	}

	// set degradation scopes based on dimensions
	allScopes := ForestModelDegradationScopes{}
	for _, kind := range fm.options.Dimensions {

		ds := fm.findAppDegradationsByKind(kind, allAppFrames)
		if len(ds) == 0 {
			continue
		}

		for dim, d := range ds {

			found := len(d.Frames)
			if found == 0 {
				continue
			}

			scope := fm.findScopeByDimension(kind, dim, allScopes)
			if scope != nil {
				continue
			}

			scope = &ForestModelDegradationScope{
				Ident: &ForestModelDegradationScopeIdent{
					Kind:      kind,
					Dimension: dim,
				},
				Found: found,
				Total: d.Total,
			}
			scope.Mass = scope.Total > 1 && scope.Ratio() >= fm.options.DegradationMass
			fm.setDegradationScopeByDimension([]string{dim}, scope, scope.Ident, allAppFrames, d.Frames)
			allScopes = append(allScopes, scope)
		}
	}

	lScopes := len(allScopes)
	if lScopes > 0 {
		fm.logger.Debug("%s: Found %d degradation scopes", fm.Name(), lScopes)
	}

	// 3. check backends among all scopes, probably it's one anomaly assuming that the backend is shared, if not then it's probably a backend issue for this scope only
	// 4. check hosts among all scopes, probably it's one anomaly assuming that the host is shared, if not then it's probably a host issue for this scope only
	// 5. check applications among all scopes, probably it's one anomaly assuming that the application is affected

	// build scores for applications based on the scope, considering similar scopes
	scoreApplications := func(scope *ForestModelDegradationScope, scopes ForestModelDegradationScopes, minScore int) ForestModelDegradationApplicationScores {

		r := ForestModelDegradationApplicationScores{}
		for name, app := range scope.Ident.Applications {

			// add defult score from the current ident
			score := &ForestModelDegradationApplicationScore{
				Application: app,
				Score:       0,
				Idents:      []*ForestModelDegradationScopeIdent{scope.Ident},
			}
			r = append(r, score)

			// add scores for the app from other scopes
			for _, sc := range scopes {
				if scope == sc {
					continue
				}
				apps := sc.Applications()
				if !slices.Contains(apps, name) {
					continue
				}
				score.Score = score.Score + 1
				if slices.Contains(score.Idents, sc.Ident) {
					continue
				}
				score.Idents = append(score.Idents, sc.Ident)
			}

			// add score for the app from similar idents
			for _, sident := range scope.Similar {
				for _, sapp := range sident.Applications {
					if sapp.Name != name {
						continue
					}
					score.Score = score.Score + 1
					if slices.Contains(score.Idents, sident) {
						continue
					}
					score.Idents = append(score.Idents, sident)
				}
			}
		}
		// delete less than min score
		r = slices.DeleteFunc(r, func(a *ForestModelDegradationApplicationScore) bool {
			return a.Score < minScore
		})
		// sort scores descending
		slices.SortFunc(r, func(a, b *ForestModelDegradationApplicationScore) int {
			return cmp.Compare(b.Score, a.Score)
		})
		return r
	}

	/*findDegradedHosts := func(app *ForestModelDegradationApplicationScope) ForestModelDegradationHostScopes {
		r := ForestModelDegradationHostScopes{}
		return r
	}*/

	// if there are no backends, check hosts. if there are no degraded hosts, the application itself is the root cause.
	// check hosts if there are degraded and probably applications from other scopes are there, if no other applications degraded on it apart from main one, the host itself is the root cause
	// if there are backends, consider the most frequent is the root cause and try to check it accordingly starting from the begining

	findLocalAnomalyByScore := func(score *ForestModelDegradationApplicationScore) *ForestModelAnomaly {

		/*backends := score.Application.Backends
		if len(backends) == 0 {
			hosts := findDegradedHosts(score.Application)
			if len(hosts) == 0 {
				return NewForestModelAnomaly(ForestModelKindApplication, score.Application.Name, score.Idents)
			}
			host := hosts[0] // need to score them
			return NewForestModelAnomaly(ForestModelKindHost, host.Name, score.Idents)
		}
		backend := backends[0] // need to score them, and find extra idents
		return NewForestModelAnomaly(ForestModelKindBackend, backend, score.Idents)*/
		return NewForestModelAnomaly(ForestModelKindApplication, score.Application.Name, score.Application.Verdict.Description(), score.Idents)
	}

	findLocalAnomalies := func(scope *ForestModelDegradationScope, scopes ForestModelDegradationScopes, anomalies ForestModelAnomalies) ForestModelAnomalies {

		r := ForestModelAnomalies{}
		scores := scoreApplications(scope, scopes, 1)
		if len(scores) == 0 {
			return r
		}

		for _, score := range scores {
			anomaly := findLocalAnomalyByScore(score)
			if !anomalies.Have(anomaly) {
				r = append(r, anomaly)
			}
		}
		return r
	}

	findAnomalies := func(scope *ForestModelDegradationScope, scopes ForestModelDegradationScopes, anomalies ForestModelAnomalies) ForestModelAnomalies {
		if scope.Mass {
			idents := ForestModelDegradationScopeIdents{scope.Ident}
			idents = append(idents, scope.Similar...)
			a := NewForestModelAnomaly(scope.Ident.Kind, scope.Ident.Dimension, "", idents)
			return ForestModelAnomalies{a}
		}
		return findLocalAnomalies(scope, scopes, anomalies)
	}

	allAnomalies := ForestModelAnomalies{}

	for _, scope := range allScopes {

		anomalies := findAnomalies(scope, allScopes, allAnomalies)

		ident := scope.Ident
		if scope.Mass {
			fm.logger.Debug("%s: Mass scope %s/%s (%d/%d) similar=%d", fm.Name(), ident.Kind, ident.Dimension, scope.Found, scope.Total, len(scope.Similar))
		} else {
			fm.logger.Debug("%s: Local scope %s/%s (%d/%d) similar=%d", fm.Name(), ident.Kind, ident.Dimension, scope.Found, scope.Total, len(scope.Similar))
		}

		if len(anomalies) > 0 {
			allAnomalies = append(allAnomalies, anomalies...)
		}

		/*cnt := 0
		for _, appScope := range ident.Applications {
			cnt++
			category := common.CaseCategoryToString(appScope.Verdict.Category())
			impact := common.CaseImpactToString(appScope.Verdict.Impact())
			score := fmt.Sprintf("%d", appScope.Verdict.Score())
			verdict := fmt.Sprintf("%s/%s/%s", category, impact, score)
			if len(appScope.Backends) > 0 {
				fm.logger.Debug("%s: Some #%d application/%s (%s) => %s", fm.Name(), cnt, appScope.Name, verdict, appScope.Backends)
			} else {
				fm.logger.Debug("%s: Some #%d application/%s (%s)", fm.Name(), cnt, appScope.Name, verdict)
			}
		}*/

	}

	return err
}

func (fm *ForestModel) Detect(data common.DataSourceData, onFrame common.ModelOnFrame) ([]common.ModelAnomaly, error) {

	als := []common.ModelAnomaly{}
	if !fm.options.Enabled {
		return als, nil
	}

	if utils.IsEmpty(data) {
		return als, nil
	}

	when := time.Now()
	name := fm.Name()

	limits := data.Limits()
	t1 := common.StampToTime(limits.First())
	t2 := common.StampToTime(limits.Last())

	fm.logger.Info("%s: Detecting from %v to %s ...", name, t1, t2)

	err := fm.detect(data, onFrame)
	if err != nil {
		fm.logger.Error("%s: Detecting failed in %s error %s", name, time.Since(when), err)
		return als, err
	}

	/*detected := fm.detections.Items()
	if len(detected) > 0 {

		/*names := data.Names()
		for k, d := range detected {

			n := names.FindByHash(k)
			what := " "
			if !utils.IsEmpty(v.verdict) {
				verdict := d.
				category := common.CaseCategoryToString(d.category())
				impact := common.CaseImpactToString(d.impact())
				score := fmt.Sprintf("%d", d.score())
				what = fmt.Sprintf(" (%s) %s %s/%s", score, verdict, category, impact)
			}
			deps := ""
			if v.deps != nil {
				deps = fmt.Sprintf(" (deps %d)", len(v.deps.Items()))
			}
			begin := common.StampToTime(v.begin)
			fm.logger.Debug("%s: Detected%s in %s%s (%d) at %s", name, what, n, deps, k, begin)
		}
	}
	anomalies := fm.detections.anomalies()*/
	//anomalyLen := len(anomalies)
	anomalyLen := 0
	fm.anomalies.Store(int64(anomalyLen))

	engineLen := fm.engines.Len()

	fm.logger.Info("%s: Detecting finished anomalies=%d engines=%d in %s", name, anomalyLen, engineLen, time.Since(when))
	return []common.ModelAnomaly{}, nil
}

func (fm *ForestModel) Status() *common.ModelStatus {

	return &common.ModelStatus{
		Engines:   fm.engines.Len(),
		Anomalies: int(fm.anomalies.Load()),
	}
}

func NewForestModel(options ForestModelOptions, observability *common.Observability, issues common.DataSourceIssues) *ForestModel {

	categories := common.StringToCaseCategories(options.DetectCategories)
	if len(categories) == 0 {
		categories = common.AllCaseCategories()
	}

	impacts := common.StringToCaseImpacts(options.DetectImpacts)
	if len(impacts) == 0 {
		impacts = common.AllCaseImpacts()
	}

	options.Filter = common.RemoveEmptyStrings(options.Filter)
	options.Dimensions = common.RemoveEmptyStrings(options.Dimensions)

	return &ForestModel{
		options:       options,
		observability: observability,
		logger:        observability.Logs(),
		appCases:      forest.NewApplicationCases(),
		hostCases:     forest.NewHostCases(),
		engines: ttlcache.New(
			ttlcache.WithTTL[common.Hash, ForestModelEngine](common.DefaultTTL(options.EngineTTL, 1*time.Hour)),
		),
		//detections: NewForestModelDetections(common.DefaultTTL(options.DetectTTL, 5*time.Minute)),
		categories: categories,
		impacts:    impacts,
		issues:     issues,
		minScore:   options.DetectScore,
	}
}
