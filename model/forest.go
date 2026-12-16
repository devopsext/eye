package model

import (
	"errors"
	"fmt"
	"maps"
	"math"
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
	hash    common.Hash
	ident   string
	frame   *forest.ApplicationFrame
	points  *forest.ApplicationFramePoints
	hosts   []*ForestModelHostFrame
	verdict *forest.ApplicationCaseVerdict
}

type ForestModelDetection struct {
	hash  common.Hash
	frame common.ModelFrame
	begin common.Stamp
	end   common.Stamp
	deps  *common.Dependencies
}

type ForestModelDetections struct {
	mu    sync.Mutex
	items *ttlcache.Cache[common.Hash, *ForestModelDetection]
}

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

	engines    *ttlcache.Cache[common.Hash, ForestModelEngine]
	detections *ForestModelDetections
	categories []common.CaseCategory
	impacts    []common.CaseImpact
	minScore   int
	trains     sync.Map
	// status
	anomalies atomic.Int64
}

const (
	ForestModelTreesNumber      = 100
	ForestModelSubsampleSize    = 256
	ForestModelOutlierRatio     = 0.01
	ForestModelDimensionAll     = "all"
	ForestModelDimensionUnknown = "unknown"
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

// ForestModelDetections

func (fd *ForestModelDetections) anomalies() []common.ModelAnomaly {

	fd.mu.Lock()
	defer fd.mu.Unlock()

	r := []common.ModelAnomaly{}
	/*fd.items.Range(func(item *ttlcache.Item[common.Hash, *ForestModelDetection]) bool {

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
	})*/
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
				value = ForestModelDimensionUnknown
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
			addAppFrame(name, hash, stamp, as, ForestModelDimensionAll, "", hashes)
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

func (fm *ForestModel) findDependecies(measurements *common.Measurements,
	found map[common.Hash]*common.Dependencies,
	hashes []common.Hash, stamps []common.Stamp) *common.Dependencies {

	if len(hashes) == 0 {
		return nil
	}

	r := common.NewDependencies()

	required := []common.Hash{}
	rest := make(map[common.Hash]*common.Dependencies)

	// find out which are already exists
	for _, h := range hashes {
		ds, ok := found[h]
		if ok {
			rest[h] = ds
			continue
		}
		required = append(required, h)
	}

	// find only required dependecies
	if len(required) > 0 {
		for _, stamp := range stamps {

			deps := measurements.Dependencies(stamp, required)
			if deps == nil {
				continue
			}

			for h, ds := range deps.Items() {
				found[h] = ds
				r.AddOrUpdate(h, ds)
			}
		}
	}

	// add the rest
	for h, ds := range rest {
		r.AddOrUpdate(h, ds)
	}

	return r
}

func (fm *ForestModel) findSimilar(measurements *common.Measurements, hash common.Hash, stamp common.Stamp) []common.Hash {

	r := []common.Hash{}
	hashes := []common.Hash{}

	// find signal for hash
	signal := measurements.FindSignal(stamp, hash)
	if utils.IsEmpty(signal) {
		return r
	}

	// gather all similar hashes, apps mostly
	as := signal.AsApplicationSignal()
	if as != nil {
		if as.Hash() > 0 {
			hashes = append(hashes, as.Hash())
		}
	}

	hs := signal.AsHostSignal()
	if hs != nil {
		if hs.Hash() > 0 {
			hashes = append(hashes, hs.Hash())
		}
	}

	if len(hashes) == 0 {
		return r
	}

	// find similar signals based on similar hashes
	signals := measurements.FindSignals(stamp, hashes)

	for _, signal := range signals {
		r = append(r, signal.Hash())
	}
	return r
}

func (fm *ForestModel) findSimilars(measurements *common.Measurements, found []*ForestModelDetection, hash common.Hash, stamps []common.Stamp) []common.Hash {

	r := []common.Hash{}

	for _, stamp := range stamps {

		similars := fm.findSimilar(measurements, hash, stamp)
		for _, h := range similars {

			if slices.Contains(r, h) {
				continue
			}

			// check if it's in found
			exists := false
			for _, f := range found {
				if f == nil {
					continue
				}
				if f.hash == h {
					exists = true
					break
				}
			}

			// skip if it's not in found
			if !exists {
				continue
			}

			r = append(r, h)
		}
	}
	return r
}

func (fm *ForestModel) setOneDetections(d *ForestModelDetection) {
	fm.detections.AddOrUpdate(d.hash, d.frame, d.begin, d.end, nil)
}

func (fm *ForestModel) setMassDetections(eligible, found []*ForestModelDetection) {

	hash := common.Hash(0)
	minStamp := common.Stamp(math.MaxUint64)
	maxStamp := common.Stamp(0)
	deps := common.NewDependencies()

	var first *ForestModelDetection

	for _, d := range eligible {

		h := d.hash
		mi := d.Begin()
		ma := d.End()

		if mi < minStamp {
			first = d
			hash = h
			minStamp = mi
		}
		if ma > maxStamp {
			maxStamp = ma
		}
	}

	if hash == 0 || first == nil {
		return
	}

	for _, d := range found {

		if d.hash == first.hash {
			continue
		}
		deps.AddOrUpdate(d.hash, nil)
	}
	fm.detections.AddOrUpdate(hash, first.frame, minStamp, maxStamp, deps)
}

/*
func (fm *ForestModel) setManyDetections(eligible, found []*ForestModelDetection, data common.DataSourceData) {

	measurements := data.Measurements()
	temp := make(map[common.Hash]*common.Dependencies)

	for _, d := range eligible {

		hash := d.hash
		min := d.begin
		max := d.end

		similars := fm.findSimilars(measurements, found, hash, []common.Stamp{min, max})
		deps := fm.findDependecies(measurements, temp, similars, []common.Stamp{min, max})

		n, exists := fm.detections.AddOrUpdate(hash, min, max, deps)
		if !exists && n != nil {
			n.verdict = d.verdict
		}
	}
}*/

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

func (fm *ForestModel) appDetect(names *common.Names, ident string, hash common.Hash, appFrames []*forest.ApplicationFrame, syncFrames *sync.Map) (*forest.ApplicationEngine, *ForestModelApplicationFrame, error) {

	var engine *forest.ApplicationEngine

	item := fm.engines.Get(hash)
	if item != nil {
		val := item.Value()
		if !utils.IsEmpty(val) {
			e, ok := val.(*forest.ApplicationEngine)
			if !ok {
				return nil, nil, nil
			}
			engine = e
		}
	}

	if engine == nil {
		fm.logger.Debug("%s: App engine not found %s (%d). Initializing...", fm.Name(), ident, hash)
		engine = forest.NewApplicationEngine(ident, hash, &fm.options.ApplicationOptions, fm.observability)
		err := engine.LoadForest(names)
		if err != nil {
			return nil, nil, err
		}
		if engine.Ready() {
			fm.engines.Set(hash, engine, ttlcache.DefaultTTL)
		}
	}

	appFrame := engine.Consolidate(appFrames)
	if appFrame == nil {
		return engine, nil, nil
	}

	if !engine.Ready() {
		fm.logger.Debug("%s: App not ready %s (%d)", fm.Name(), ident, hash)
		return engine, nil, nil
	}

	stamp := appFrame.Stamp()
	if !engine.Exists(stamp) {
		fm.logger.Debug("%s: App doesn't exist %s (%d) on %v", fm.Name(), ident, hash, common.StampToTime(stamp))
		return engine, nil, nil
	}

	appPoints, appVerdict := engine.Diagnose(appFrame, fm.appCases)
	if appPoints == nil {
		return engine, nil, nil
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
	return engine, modelAppFrame, nil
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

type ForestModelDegradationScopeApplication struct {
	Name    string
	Verdict *forest.ApplicationCaseVerdict
}

type ForestModelDegradationScopeHost struct {
	Name    string
	Verdict *forest.HostCaseVerdict
}

type ForestModelDegradationScope struct {
	Kind         string
	Dimension    string
	Mass         bool
	Found        int
	Total        int
	Applications map[string]*ForestModelDegradationScopeApplication
	Hosts        map[string]*ForestModelDegradationScopeHost
	Related      []*ForestModelDegradationScope
}

func (fm *ForestModel) findScopeByDimension(kind, dimension string, scopes []*ForestModelDegradationScope) *ForestModelDegradationScope {

	for _, scope := range scopes {
		if (scope.Kind == kind) && (scope.Dimension == dimension) {
			return scope
		}
		if len(scope.Related) == 0 {
			continue
		}
		return fm.findScopeByDimension(kind, dimension, scope.Related)
	}
	return nil
}

func (fm *ForestModel) setAppDegradationScopeByDimension(parent *ForestModelDegradationScope, dims []string, allFrames []*ForestModelApplicationFrame, frames []*ForestModelApplicationFrame) {

	getFrameHosts := func(frame *ForestModelApplicationFrame) []string {
		r := []string{}
		for _, host := range frame.hosts {
			r = append(r, host.Name())
		}
		return common.Unique(r)
	}

	getFramesAppsAndHosts := func() (map[string]*ForestModelDegradationScopeApplication, map[string]*ForestModelDegradationScopeHost) {

		apps := make(map[string]*ForestModelDegradationScopeApplication)
		hosts := make(map[string]*ForestModelDegradationScopeHost)

		for _, appFrame := range frames {

			if appFrame.verdict == nil {
				continue
			}

			appName := appFrame.Name()
			app, ok := apps[appName]
			if !ok {
				app = &ForestModelDegradationScopeApplication{
					Name:    appName,
					Verdict: appFrame.verdict,
				}
			} else {
				if app.Verdict.Score() < appFrame.verdict.Score() {
					app.Verdict = appFrame.verdict
				}
			}
			apps[appName] = app

			for _, hostFrame := range appFrame.hosts {
				if hostFrame.verdict == nil {
					continue
				}

				hostName := hostFrame.Name()
				host, ok := hosts[hostName]
				if !ok {
					host = &ForestModelDegradationScopeHost{
						Name:    hostName,
						Verdict: hostFrame.verdict,
					}
				} else {
					if host.Verdict.Score() < hostFrame.verdict.Score() {
						host.Verdict = hostFrame.verdict
					}
				}
				hosts[hostName] = host
			}
		}
		return apps, hosts
	}

	parent.Applications, parent.Hosts = getFramesAppsAndHosts()
	appKeys := slices.Collect(maps.Keys(parent.Applications))
	hostKeys := slices.Collect(maps.Keys(parent.Hosts))

	scopeFrames := make(map[*ForestModelDegradationScope][]*ForestModelApplicationFrame)
	scopeDims := []string{}
	foundFrames := allFrames

	for _, frame := range foundFrames {

		dim := frame.Dimension()

		if slices.Contains(dims, dim) {
			continue
		}

		if !fm.verdictEligible(frame.verdict) {
			continue
		}

		name := frame.Name()
		if !slices.Contains(appKeys, name) {
			continue
		}

		hostExists := false
		hosts := getFrameHosts(frame)
		for _, host := range hosts {
			if slices.Contains(hostKeys, host) {
				hostExists = true
				break
			}
		}
		if !hostExists {
			continue
		}

		kind := frame.Kind()
		scope := fm.findScopeByDimension(kind, dim, parent.Related)
		if scope == nil {
			scope = &ForestModelDegradationScope{
				Kind:      kind,
				Dimension: dim,
			}
			parent.Related = append(parent.Related, scope)
			scopeDims = append(scopeDims, dim)
		}

		frames, ok := scopeFrames[scope]
		if !ok {
			frames = []*ForestModelApplicationFrame{}
		}
		frames = append(frames, frame)
		scopeFrames[scope] = frames
	}

	if len(scopeDims) == 0 {
		return
	}
	scopeDims = append(scopeDims, parent.Dimension)
	scopeDims = common.Unique(scopeDims)
	for scope, frames := range scopeFrames {
		fm.setAppDegradationScopeByDimension(scope, scopeDims, allFrames, frames)
	}
}

func (fm *ForestModel) detect(data common.DataSourceData, onFrame common.ModelOnFrame) error {

	names := data.Names()

	hashes := fm.findHashes(data.Names(), fm.options.Filter)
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

			name := names.FindByHash(hostHash)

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

					name := names.FindByHash(appHash)
					ident := fmt.Sprintf("%s/%s/%s", kind, dim, name)
					identHash := names.AddOrUpdate(ident)

					fm.logger.Debug("%s: App detecting %s (%d)", fm.Name(), ident, identHash)

					// check existence
					if _, ok := fm.trains.Load(identHash); ok {
						fm.logger.Debug("%s: App training found %s (%d). Skipped", fm.Name(), ident, identHash)
						return nil
					}

					when := time.Now()

					engine, appFrame, err := fm.appDetect(names, ident, identHash, frames, syncFrames)
					if err != nil {
						errs <- err
						return nil
					}

					if appFrame != nil {
						syncFrames.Store(identHash, appFrame)
						if onFrame != nil && appFrame.points != nil {
							go onFrame(appFrame)
						}
					}
					hnames := " "
					if engine != nil {
						hosts := engine.Hosts()
						if len(hosts) > 0 {
							hostNames := names.FindByHashes(hosts)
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

	getAppFrames := func() []*ForestModelApplicationFrame {
		r := []*ForestModelApplicationFrame{}
		syncFrames.Range(func(key, value any) bool {
			frame, ok := value.(*ForestModelApplicationFrame)
			if ok {
				r = append(r, frame)
			}
			return true
		})
		return r
	}
	allAppFrames := getAppFrames()

	scopes := []*ForestModelDegradationScope{}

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

			scope := fm.findScopeByDimension(kind, dim, scopes)
			if scope != nil {
				continue
			}

			p := float64((found * 100) / d.Total)

			scope = &ForestModelDegradationScope{
				Kind:      kind,
				Dimension: dim,
				Mass:      p >= fm.options.DegradationMass,
				Found:     found,
				Total:     d.Total,
			}
			fm.setAppDegradationScopeByDimension(scope, []string{dim}, allAppFrames, d.Frames)
			scopes = append(scopes, scope)
		}
	}

	lScopes := len(scopes)
	if lScopes > 0 {
		fm.logger.Debug("%s: Found %d degradation scopes", fm.Name(), lScopes)
	}

	for _, scope := range scopes {

		if scope.Mass {
			fm.logger.Debug("%s: Mass degradation by %s/%s (%d/%d)", fm.Name(), scope.Kind, scope.Dimension, scope.Found, scope.Total)
		} else {
			fm.logger.Debug("%s: Some degradation by %s/%s (%d/%d)", fm.Name(), scope.Kind, scope.Dimension, scope.Found, scope.Total)
		}
	}

	/*

		all := []*ForestModelDetection{}
		eligible := []*ForestModelDetection{}

		// find all & eligible detections
		/*detectionFrames.Range(func(key, value any) bool {

			hash := key.(common.Hash)
			appFrame, ok := value.(*ForestModelApplicationFrame)
			if ok {
				detection := NewForestModelDetection(hash, appFrame, appFrame.begin(), appFrame.end(), nil)
				all = append(all, detection)
				if detection.eligible(fm.categories, fm.impacts, fm.minScore) {
					eligible = append(eligible, detection)
				}
			}
			return true
		})*/
	/*detectionFrames.Range(func(key, value any) bool {

		hash := key.(common.Hash)
		appFrame, ok := value.(*ForestModelApplicationFrame)
		if ok {
			detection := NewForestModelDetection(hash, appFrame, appFrame.begin(), appFrame.end(), nil)
			all = append(all, detection)
			if detection.eligible(fm.categories, fm.impacts, fm.minScore) {
				eligible = append(eligible, detection)
			}
		}
		return true
	})*/
	/*
		l1 := len(eligible)
		l2 := len(all)

		// if not eligible => exit
		if l1 == 0 {
			return err
		}

		// if just one
		if l1 == 1 {
			fm.setOneDetections(eligible[0])
			return err
		}

		// sort by score
		slices.SortFunc(eligible, func(a *ForestModelDetection, b *ForestModelDetection) int {
			return cmp.Compare(b.score(), a.score())
		})

		p := float64((l1 * 100) / l2)

		// if mass triggered => only mass detection
		if p >= fm.options.DetectMass {
			fm.setMassDetections(eligible, all)
			return err
		}

		// if not mass triggered => per hash detection
		//fm.setManyDetections(eligible, all, data)*/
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

	detected := fm.detections.Items()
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
		}*/
	}
	anomalies := fm.detections.anomalies()
	anomalyLen := len(anomalies)
	fm.anomalies.Store(int64(anomalyLen))

	engineLen := fm.engines.Len()

	fm.logger.Info("%s: Detecting finished anomalies=%d engines=%d in %s", name, anomalyLen, engineLen, time.Since(when))
	return anomalies, nil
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
		detections: NewForestModelDetections(common.DefaultTTL(options.DetectTTL, 5*time.Minute)),
		categories: categories,
		impacts:    impacts,
		issues:     issues,
		minScore:   options.DetectScore,
	}
}
