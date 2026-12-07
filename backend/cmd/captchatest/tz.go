package main

import "time"

// venueBeijingLoc 引用 config 包的北京时区（避免多包初始化，直接复制定义）。
// 与 internal/config.BeijingLoc 保持一致：UTC+8 固定偏移。
var venueBeijingLoc = time.FixedZone("Asia/Shanghai", 8*3600)
