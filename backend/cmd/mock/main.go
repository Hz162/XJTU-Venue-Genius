package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"log"
	"math/rand/v2"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"xjtu-venue-genius/internal/api"
	"xjtu-venue-genius/internal/auth"
	"xjtu-venue-genius/internal/config"
	"xjtu-venue-genius/internal/engine"
	"xjtu-venue-genius/internal/session"
	"xjtu-venue-genius/internal/vault"
	"xjtu-venue-genius/internal/venue"
)

type mockAuth struct {
	mgr *session.Manager
}

func (m *mockAuth) IsSessionAlive(ctx context.Context) bool { return m.mgr.IsLoggedIn() }
func (m *mockAuth) Login(ctx context.Context, account, password, captcha string) error {
	if strings.TrimSpace(account) == "" || password == "" {
		return fmt.Errorf("请输入学号和密码")
	}
	if strings.EqualFold(account, "mfa") && captcha == "" {
		return &auth.MFANeededError{State: "mock-mfa", Reason: "模拟 MFA 验证"}
	}
	m.mgr.SetCredentials(account, password)
	m.mgr.SetLoggedIn(true)
	m.mgr.BumpEpoch()
	return nil
}
func (m *mockAuth) FetchCaptcha(ctx context.Context) ([]byte, string, error) {
	img := image.NewRGBA(image.Rect(0, 0, 120, 40))
	draw.Draw(img, img.Bounds(), &image.Uniform{color.RGBA{230, 240, 255, 255}}, image.Point{}, draw.Src)
	var buf bytes.Buffer
	_ = jpeg.Encode(&buf, img, nil)
	return buf.Bytes(), "image/jpeg", nil
}
func (m *mockAuth) InitMFA(ctx context.Context, mfaType string) (*auth.MFAInitResult, error) {
	return &auth.MFAInitResult{Target: "138****8888", Type: mfaType}, nil
}
func (m *mockAuth) SendMFACode(ctx context.Context) error { return nil }
func (m *mockAuth) VerifyMFACode(ctx context.Context, code string, trustDevice bool) error {
	if strings.TrimSpace(code) == "" {
		return fmt.Errorf("验证码不能为空")
	}
	m.mgr.SetLoggedIn(true)
	m.mgr.BumpEpoch()
	return nil
}
func (m *mockAuth) ChooseAccount(ctx context.Context, label string) error {
	m.mgr.SetLoggedIn(true)
	return nil
}
func (m *mockAuth) OAuthLoginURL() string { return session.VenueOAuthURL }

type mockVenueAPI struct {
	mu               sync.Mutex
	scenario         string
	releaseAt        time.Time
	bookedKeys       map[string]bool
	captchaTargets   map[string]int
	orders           []venue.OrderInfo
	orderSeq         int
	captchaSeq       int
	contentionFired  bool
	quirkFailCounter int
}

func newMockVenueAPI() *mockVenueAPI {
	return &mockVenueAPI{
		scenario:       "normal",
		bookedKeys:     make(map[string]bool),
		captchaTargets: make(map[string]int),
		orders: []venue.OrderInfo{
			{
				OrderID:   "MOCK-20261203-001",
				Status:    0,
				CreatedAt: "2026-12-03 10:15:00",
				Price:     40,
				Details: []venue.OrderDetail{
					{Date: time.Now().In(config.BeijingLoc).AddDate(0, 0, 2).Format("2006-01-02"), TimeSlot: "18:00-19:00", AreaName: "3号场", Price: 20, ServiceID: "101", ServiceName: "思源羽毛球馆"},
					{Date: time.Now().In(config.BeijingLoc).AddDate(0, 0, 2).Format("2006-01-02"), TimeSlot: "19:00-20:00", AreaName: "3号场", Price: 20, ServiceID: "101", ServiceName: "思源羽毛球馆"},
				},
			},
		},
	}
}

func (m *mockVenueAPI) SetScenario(scenario string, releaseInSec int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if scenario == "" {
		scenario = "normal"
	}
	m.scenario = scenario
	m.contentionFired = false
	m.quirkFailCounter = 0
	if releaseInSec <= 0 {
		releaseInSec = 5
	}
	m.releaseAt = time.Now().Add(time.Duration(releaseInSec) * time.Second)
}

func (m *mockVenueAPI) FetchVenues(ctx context.Context) ([]venue.Venue, error) {
	return []venue.Venue{
		{ID: 101, Name: "思源羽毛球馆", Address: "兴庆校区思源学生活动中心", IconType: "icon-badminton", AdvanceDay: 7, AdvanceNum: 4},
		{ID: 102, Name: "文体中心乒乓球馆", Address: "兴庆校区文体中心二层", IconType: "icon-pingpong", AdvanceDay: 7, AdvanceNum: 4},
		{ID: 103, Name: "兴庆游泳馆", Address: "兴庆校区游泳馆", IconType: "icon-swim", AdvanceDay: 5, AdvanceNum: 2},
	}, nil
}

func (m *mockVenueAPI) FetchSlots(ctx context.Context, serviceID int, date string, includeLocked bool) ([]venue.AreaSlot, error) {
	m.mu.Lock()
	sc := m.scenario
	relAt := m.releaseAt
	m.mu.Unlock()

	if sc == "auth_expired" {
		return nil, venue.ErrAuthExpired
	}
	if sc == "sprint_countdown" && time.Now().Before(relAt) {
		return nil, &venue.NoticeError{Message: "未到预订时间"}
	}

	timeSlots := []string{"08:00-09:00", "09:00-10:00", "14:00-15:00", "15:00-16:00", "18:00-19:00", "19:00-20:00", "20:00-21:00"}
	var courts []string
	price := 20.0
	switch serviceID {
	case 101:
		courts = []string{"1号场", "2号场", "3号场", "4号场", "5号场", "6号场"}
		price = 20
	case 102:
		courts = []string{"1号台", "2号台", "3号台", "4号台"}
		price = 10
	default:
		courts = []string{"预订"}
		price = 15
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	out := make([]venue.AreaSlot, 0, len(timeSlots)*len(courts))
	for ti, ts := range timeSlots {
		stockID := int64(serviceID*1000 + ti + 1)
		for ci, court := range courts {
			areaID := int64(serviceID*10000 + ti*100 + ci + 1)
			key := fmt.Sprintf("%d|%s|%d|%d", serviceID, date, stockID, areaID)

			surplus := 1
			if serviceID == 103 {
				surplus = 12
			}
			if (ti+ci)%3 == 0 && court != "3号场" && court != "4号场" {
				surplus = 0
			}
			if sc == "watch_drop" && time.Now().Before(relAt) {
				surplus = 0
			}
			if m.bookedKeys[key] {
				surplus = 0
			}
			if surplus == 0 && !includeLocked {
				continue
			}
			allCount := 1
			usingNum := 0
			if serviceID == 103 {
				allCount = 20
				usingNum = allCount - surplus
			} else if surplus == 0 {
				usingNum = 1
			}
			out = append(out, venue.AreaSlot{
				AreaDetailID: areaID,
				AreaName:     court,
				StockID:      stockID,
				TimeSlot:     ts,
				Price:        price,
				Date:         date,
				AllCount:     allCount,
				UsingNum:     usingNum,
				Surplus:      surplus,
				ServiceID:    strconv.Itoa(serviceID),
			})
		}
	}
	return out, nil
}

func (m *mockVenueAPI) GenerateCaptcha(ctx context.Context, serviceID int) (*venue.CaptchaData, error) {
	m.mu.Lock()
	m.captchaSeq++
	id := fmt.Sprintf("mock-cap-%d", m.captchaSeq)
	sc := m.scenario
	target260 := 60 + rand.IntN(135)
	m.captchaTargets[id] = target260
	m.mu.Unlock()

	bgW, bgH := 520, 300
	slW, slH := 96, 300
	cutX := target260 * bgW / 260
	cutY := 95
	pieceSize := 84

	bg := image.NewRGBA(image.Rect(0, 0, bgW, bgH))
	for y := 0; y < bgH; y++ {
		for x := 0; x < bgW; x++ {
			bg.SetRGBA(x, y, color.RGBA{
				R: uint8(45 + (x*140)/bgW),
				G: uint8(95 + (y*110)/bgH),
				B: uint8(165 + ((x+y)*70)/(bgW+bgH)),
				A: 255,
			})
		}
	}
	notch := image.Rect(cutX, cutY, cutX+pieceSize, cutY+pieceSize)
	draw.Draw(bg, notch, &image.Uniform{color.RGBA{25, 35, 55, 255}}, image.Point{}, draw.Src)

	sl := image.NewNRGBA(image.Rect(0, 0, slW, slH))
	pieceRect := image.Rect(4, cutY, 4+pieceSize, cutY+pieceSize)
	draw.Draw(sl, pieceRect, &image.Uniform{color.RGBA{250, 200, 70, 240}}, image.Point{}, draw.Src)

	var bgBuf, slBuf bytes.Buffer
	_ = jpeg.Encode(&bgBuf, bg, &jpeg.Options{Quality: 85})
	_ = png.Encode(&slBuf, sl)

	repBgW, repBgH, repSlW, repSlH := bgW, bgH, slW, slH
	if sc == "zero_dims" {
		repBgW, repBgH, repSlW, repSlH = 0, 0, 0, 0
	}

	return &venue.CaptchaData{
		ID:              id,
		BackgroundImage: "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(bgBuf.Bytes()),
		SliderImage:     "data:image/png;base64," + base64.StdEncoding.EncodeToString(slBuf.Bytes()),
		BgWidth:         repBgW,
		BgHeight:        repBgH,
		SliderWidth:     repSlW,
		SliderHeight:    repSlH,
	}, nil
}

func (m *mockVenueAPI) SubmitBooking(ctx context.Context, serviceID int, slots []venue.AreaSlot, captchaID string, slider venue.SliderResult) (*venue.BookingResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.scenario == "unpaid_block" {
		return &venue.BookingResult{
			Success:   false,
			Message:   "您有未支付订单，请先前往支付后再预订",
			ErrorKind: venue.ErrKindAccountBlock,
		}, nil
	}
	if m.scenario == "contention_fallback" && !m.contentionFired {
		m.contentionFired = true
		return &venue.BookingResult{
			Success:   false,
			Message:   "该时段已被预订，请选择其他场地",
			ErrorKind: venue.ErrKindSlotTaken,
		}, nil
	}

	if m.scenario == "quirk_retry" && m.quirkFailCounter < 1 {
		m.quirkFailCounter++
		return &venue.BookingResult{
			Success:   false,
			Message:   "验证码有误（模拟服务端首次误报）",
			ErrorKind: venue.ErrKindCaptcha,
		}, nil
	}

	if target, ok := m.captchaTargets[captchaID]; ok {
		if len(slider.TrackList) == 0 {
			return &venue.BookingResult{
				Success:   false,
				Message:   "缺少有效滑动轨迹，请手动拖动滑块",
				ErrorKind: venue.ErrKindCaptcha,
			}, nil
		}
		finalX := slider.TrackList[len(slider.TrackList)-1].X
		diff := finalX - target
		if diff < 0 {
			diff = -diff
		}
		if diff > 16 {
			return &venue.BookingResult{
				Success:   false,
				Message:   "滑块拼图未对齐，请重试",
				ErrorKind: venue.ErrKindCaptcha,
			}, nil
		}
	}

	m.orderSeq++
	orderID := fmt.Sprintf("MOCK-%s-%03d", time.Now().In(config.BeijingLoc).Format("20060102"), m.orderSeq+1)
	var total float64
	details := make([]venue.OrderDetail, 0, len(slots))
	for _, s := range slots {
		total += s.Price
		key := fmt.Sprintf("%d|%s|%d|%d", serviceID, s.Date, s.StockID, s.AreaDetailID)
		m.bookedKeys[key] = true
		details = append(details, venue.OrderDetail{
			Date:        s.Date,
			TimeSlot:    s.TimeSlot,
			AreaName:    s.AreaName,
			Price:       s.Price,
			ServiceID:   strconv.Itoa(serviceID),
			ServiceName: venueNameByID(serviceID),
		})
	}
	ord := venue.OrderInfo{
		OrderID:   orderID,
		Status:    0,
		CreatedAt: time.Now().In(config.BeijingLoc).Format("2006-01-02 15:04:05"),
		Price:     total,
		Details:   details,
	}
	m.orders = append([]venue.OrderInfo{ord}, m.orders...)

	return &venue.BookingResult{
		Success:    true,
		OrderID:    orderID,
		Price:      total,
		Message:    "预订成功（Mock）",
		ErrorKind:  venue.ErrKindNone,
		PaymentURL: m.PaymentURL(orderID),
	}, nil
}

func (m *mockVenueAPI) FetchOrders(ctx context.Context, page, pageSize int) (*venue.OrderPage, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if page < 1 {
		page = 1
	}
	if pageSize < 1 {
		pageSize = 20
	}
	now := time.Now()
	total := len(m.orders)
	start := (page - 1) * pageSize
	if start > total {
		start = total
	}
	end := start + pageSize
	if end > total {
		end = total
	}
	slice := m.orders[start:end]
	out := make([]venue.OrderInfo, len(slice))
	for i, o := range slice {
		cp := o
		cp.ComputeDerived(now, m.PaymentURL(cp.OrderID))
		out[i] = cp
	}
	return &venue.OrderPage{
		Orders:        out,
		Page:          page,
		PageSize:      pageSize,
		Total:         &total,
		HasMore:       end < total,
		OAuthLoginURL: m.OAuthLoginURL(),
	}, nil
}

func (m *mockVenueAPI) CancelOrder(ctx context.Context, orderID string) (*venue.OrderActionResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.orders {
		if m.orders[i].OrderID == orderID {
			m.orders[i].Status = 2
			return &venue.OrderActionResult{Success: true, Message: "订单已取消（Mock）"}, nil
		}
	}
	return &venue.OrderActionResult{Success: false, Message: "未找到订单"}, nil
}

func (m *mockVenueAPI) PayOrder(ctx context.Context, orderID, payPassword string) (*venue.PayResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.orders {
		if m.orders[i].OrderID != orderID {
			continue
		}
		ord := &m.orders[i]
		if ord.Status == 1 {
			return &venue.PayResult{
				Success:    true,
				OrderID:    orderID,
				PaidAmount: ord.Price,
				Message:    "订单已支付（Mock）",
				PaymentURL: m.PaymentURL(orderID),
			}, nil
		}
		if ord.Status != 0 {
			return &venue.PayResult{
				Success:    false,
				OrderID:    orderID,
				ErrorKind:  "invalid_status",
				Message:    "当前订单状态不可支付",
				PaymentURL: m.PaymentURL(orderID),
			}, nil
		}
		pin := strings.TrimSpace(payPassword)
		if pin != "" {
			validDigits := len(pin) == 6
			for j := 0; validDigits && j < 6; j++ {
				if pin[j] < '0' || pin[j] > '9' {
					validDigits = false
				}
			}
			if !validDigits {
				return &venue.PayResult{
					Success:        false,
					OrderID:        orderID,
					PasswordNeeded: true,
					ErrorKind:      "invalid_password",
					Message:        "校园卡支付密码必须为 6 位数字",
					PaymentURL:     m.PaymentURL(orderID),
				}, nil
			}
		}
		if ord.Price >= 30 && pin == "" {
			return &venue.PayResult{
				Success:        false,
				OrderID:        orderID,
				PaidAmount:     ord.Price,
				PasswordNeeded: true,
				ErrorKind:      "password_needed",
				Message:        fmt.Sprintf("订单金额 ¥%.2f 需输入 6 位一卡通支付密码", ord.Price),
				PaymentURL:     m.PaymentURL(orderID),
			}, nil
		}
		if payPassword == "000000" {
			return &venue.PayResult{
				Success:        false,
				OrderID:        orderID,
				PaidAmount:     ord.Price,
				PasswordNeeded: true,
				ErrorKind:      "wrong_password",
				Message:        "一卡通支付密码错误，请核对后重试",
				PaymentURL:     m.PaymentURL(orderID),
			}, nil
		}
		ord.Status = 1
		return &venue.PayResult{
			Success:         true,
			OrderID:         orderID,
			PlatformOrderID: "MOCK-PAY-" + orderID,
			PaidAmount:      ord.Price,
			Message:         "一卡通自动支付成功（Mock）",
			PaymentURL:      m.PaymentURL(orderID),
		}, nil
	}
	return &venue.PayResult{
		Success:    false,
		OrderID:    orderID,
		ErrorKind:  "not_found",
		Message:    "未找到待支付订单",
		PaymentURL: m.PaymentURL(orderID),
	}, nil
}

func (m *mockVenueAPI) ProbeClockOffset(ctx context.Context) (time.Duration, error) { return 0, nil }
func (m *mockVenueAPI) PaymentURL(orderID string) string {
	return fmt.Sprintf("%s/web/pay/show.html?id=%s", session.VenueBaseURL, orderID)
}
func (m *mockVenueAPI) OAuthLoginURL() string { return session.VenueOAuthURL }

func venueNameByID(id int) string {
	switch id {
	case 101:
		return "思源羽毛球馆"
	case 102:
		return "文体中心乒乓球馆"
	case 103:
		return "兴庆游泳馆"
	default:
		return fmt.Sprintf("场馆 #%d", id)
	}
}

func buildMockRouter(cfgDir string) http.Handler {
	store, err := config.Load(cfgDir)
	if err != nil {
		log.Fatalf("load mock config: %v", err)
	}
	vaultStore := vault.NewStore(cfgDir)
	mgr := session.NewManager(cfgDir)
	if creds, err := vaultStore.Load(); err == nil && creds.Account != "" && creds.LoginPassword != "" {
		mgr.SetCredentials(creds.Account, creds.LoginPassword)
	}
	mAuth := &mockAuth{mgr: mgr}
	mAPI := newMockVenueAPI()
	bc := engine.NewBroadcaster()
	eng := engine.New(store, mgr, nil, mAPI, bc, nil)
	eng.SetVault(vaultStore)

	return api.NewRouter(api.RouterDeps{
		Store:       store,
		Vault:       vaultStore,
		Session:     mgr,
		Auth:        mAuth,
		Venue:       mAPI,
		Engine:      eng,
		Broadcaster: bc,
		Version:     "1.0.0-mock",
		MockMode:    true,
		ExtraRoutes: func(r chi.Router) {
			r.Post("/api/mock/scenario", func(w http.ResponseWriter, r *http.Request) {
				var req struct {
					Scenario         string `json:"scenario"`
					ReleaseInSeconds int    `json:"releaseInSeconds"`
				}
				_ = json.NewDecoder(r.Body).Decode(&req)
				mAPI.SetScenario(req.Scenario, req.ReleaseInSeconds)
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{
					"ok":       true,
					"scenario": req.Scenario,
				})
			})
		},
	})
}

func findAvailablePort(preferred string) string {
	p, err := strconv.Atoi(preferred)
	if err != nil {
		p = 18732
	}
	for i := 0; i < 100; i++ {
		port := strconv.Itoa(p + i)
		ln, err := net.Listen("tcp", "127.0.0.1:"+port)
		if err == nil {
			_ = ln.Close()
			return port
		}
	}
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	defer ln.Close()
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	return port
}

func main() {
	tmpDir, err := os.MkdirTemp("", "xjtu-venue-mock-*")
	if err != nil {
		log.Fatal(err)
	}
	defer os.RemoveAll(tmpDir)

	router := buildMockRouter(tmpDir)
	preferred := os.Getenv("PORT")
	if preferred == "" {
		preferred = "18732"
	}
	port := findAvailablePort(preferred)
	addr := "127.0.0.1:" + port
	fmt.Printf("PORT=%s\n", port)
	fmt.Printf("XJTU Venue Genius MOCK backend listening on http://%s\n", addr)
	log.Fatal(http.ListenAndServe(addr, router))
}
