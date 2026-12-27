package web

import "embed"

// Assets chứa toàn bộ HTML/CSS/JS của giao diện Rclone Easy được nhúng trực tiếp vào file .exe.
//
//go:embed index.html style.css app.js
var Assets embed.FS
