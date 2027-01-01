# KaraokeMV

โปรแกรมเล่นวิดีโอคาราโอเกะสำหรับ Windows เล่นวิดีโอเต็มจอ ค้นหาและจองเพลงซ้อนบนวิดีโอ รองรับแป้นพิมพ์ไทย และสองจอ

- เวอร์ชัน: 0.1.0
- ลิขสิทธิ์: MIT ดูไฟล์ [LICENSE](LICENSE)
- ผู้สร้าง: Thanagrid Singprasoed ([@Jojokung-si](https://github.com/Jojokung-si))
- ประวัติการเปลี่ยนแปลง: [CHANGELOG.md](CHANGELOG.md)
- คู่มือการใช้งาน: [README.txt](README.txt)

## สิ่งที่ต้องมีเพื่อใช้งาน

ไฟล์เพลงและวิดีโอไม่ได้แนบมากับโปรแกรม และต้องมี mpv (ตัวเล่นวิดีโอ) ติดตั้งแยกต่างหาก ดูวิธีในคู่มือ

## Build จากซอร์ส

ต้องใช้ Go (ทดสอบกับ Go 1.21 ขึ้นไป) รันในโฟลเดอร์นี้:

```
GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "-H windowsgui -s -w" -o KaraokeMV.exe .
```

ไฟล์ `icon_windows_amd64.syso` ฝังไอคอนและข้อมูลเวอร์ชันให้ไฟล์ exe ต้องมีไฟล์นี้ในโฟลเดอร์เดียวกับซอร์ส

## การทดสอบบน Linux

```
go test ./...
```

## ร่วมพัฒนา

แจ้งบั๊กหรือเสนอฟีเจอร์ได้ที่หน้า Issues ส่ง Pull Request มาได้เลย โดยขอให้ทดสอบด้วย `go test ./...` และ `gofmt -l .` ก่อนส่ง
