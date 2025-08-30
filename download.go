package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"image/color"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/widget"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/transform"
)

type VideoInfo struct {
        ID          string
        Title       string
        URL         string
        Description string
}

type App struct {
        window          fyne.Window
        urlEntry        *widget.Entry
        downloadBtn     *widget.Button
        logContainer    *container.Scroll
        logBox          *fyne.Container
        videos          []VideoInfo
        updateChan      chan LogEntry
        taskFolder      string
        listProgressBar *widget.ProgressBar
        downloadBar     *widget.ProgressBar
}

type LogEntry struct {
        Message string
        Kind    string // info, error, warn, success
}

func main() {
        a := app.New()
        w := a.NewWindow("YouTube Downloader")
        w.Resize(fyne.NewSize(800, 700))

        myApp := &App{
                window:     w,
                updateChan: make(chan LogEntry, 500),
                videos:     []VideoInfo{},
        }

        myApp.buildUI()
        go myApp.listenUpdates()

        w.ShowAndRun()
}

func (a *App) buildUI() {
        a.urlEntry = widget.NewEntry()
        a.urlEntry.SetPlaceHolder("Введите ссылку на канал или плейлист")

        a.downloadBtn = widget.NewButton("Скачать", func() {
                go a.fetchAndDownload()
        })

        a.listProgressBar = widget.NewProgressBar()
        a.listProgressBar.Hide()

        a.downloadBar = widget.NewProgressBar()
        a.downloadBar.Hide()

        a.logBox = container.NewVBox()
        a.logContainer = container.NewVScroll(a.logBox)
        a.logContainer.SetMinSize(fyne.NewSize(780, 400))

        content := container.NewBorder(
                container.NewVBox(
                        a.urlEntry,
                        a.downloadBtn,
                        widget.NewLabel("Прогресс получения списка:"),
                        a.listProgressBar,
                        widget.NewLabel("Прогресс скачивания:"),
                        a.downloadBar,
                ),
                nil, nil, nil,
                a.logContainer,
        )

        a.window.SetContent(content)
}

func (a *App) listenUpdates() {
        for entry := range a.updateChan {
                var c color.Color = color.White
                switch entry.Kind {
                case "error":
                        c = color.RGBA{R: 255, G: 80, B: 80, A: 255}
                case "warn":
                        c = color.RGBA{R: 255, G: 200, B: 50, A: 255}
                case "info":
                        c = color.RGBA{R: 50, G: 150, B: 255, A: 255}
                case "success":
                        c = color.RGBA{R: 80, G: 255, B: 80, A: 255}
                }
                text := canvas.NewText(entry.Message, c)
                text.TextStyle = fyne.TextStyle{Monospace: true}

                a.logBox.Add(text)
                a.logContainer.ScrollToBottom()
        }
}

func (a *App) fetchAndDownload() {
        url := strings.TrimSpace(a.urlEntry.Text)
        if url == "" {
                a.updateChan <- LogEntry{"Ошибка: пустой URL", "error"}
                return
        }

        a.updateChan <- LogEntry{"Запуск процесса...", "info"}

        _, err := exec.LookPath("yt-dlp")
        if err != nil {
                a.updateChan <- LogEntry{"Ошибка: yt-dlp не найден. Установите yt-dlp и добавьте в PATH.", "error"}
                return
        }

        a.updateChan <- LogEntry{"Получение списка видео...", "info"}
        a.listProgressBar.SetValue(0)
        a.listProgressBar.Show()
        a.downloadBar.Hide()

        // Получаем список ID видео
        cmd := exec.Command("yt-dlp", "--flat-playlist", "--print", "%(id)s", url)
        hideCmdWindow(cmd)

        output, err := cmd.CombinedOutput()
        if err != nil {
                a.updateChan <- LogEntry{fmt.Sprintf("Ошибка получения списка: %v", err), "error"}
                a.updateChan <- LogEntry{string(output), "error"}
                return
        }

        lines := strings.Split(strings.TrimSpace(string(output)), "\n")
        if len(lines) == 0 {
                a.updateChan <- LogEntry{"Видео не найдены.", "warn"}
                a.listProgressBar.Hide()
                return
        }

        a.updateChan <- LogEntry{fmt.Sprintf("Найдено %d видео", len(lines)), "success"}

        // Создаем папку для загрузки
        timestamp := time.Now().Format("2006-01-02_15-04-05")
        a.taskFolder = "download_" + timestamp
        os.MkdirAll(a.taskFolder, 0755)

        a.videos = nil
        for i, id := range lines {
                videoURL := "https://www.youtube.com/watch?v=" + id
                title, desc := a.getVideoMeta(videoURL)
                a.videos = append(a.videos, VideoInfo{
                        ID:          id,
                        URL:         videoURL,
                        Title:       title,
                        Description: desc,
                })
                a.updateChan <- LogEntry{fmt.Sprintf("[%d/%d] %s — %s", i+1, len(lines), title, videoURL), "info"}
                a.listProgressBar.SetValue(float64(i+1) / float64(len(lines)))
        }

        a.listProgressBar.Hide()
        a.updateChan <- LogEntry{"Начинаем скачивание...", "info"}
        a.downloadBar.SetValue(0)
        a.downloadBar.Show()

        // Скачивание каждого видео
        for i, v := range a.videos {
                a.updateChan <- LogEntry{fmt.Sprintf("▶ [%d/%d] Скачивание: %s", i+1, len(a.videos), v.Title), "info"}

                cmd := exec.Command("yt-dlp",
                        "-f", "bestvideo[height<=1080]+bestaudio/best",
                        "--merge-output-format", "mp4",
                        "--newline",
                        "-o", filepath.Join(a.taskFolder, "%(title)s.%(ext)s"),
                        v.URL,
                )
                hideCmdWindow(cmd)

                stdout, _ := cmd.StdoutPipe()
                stderr, _ := cmd.StderrPipe()
                cmd.Start()

                // Обработка stdout
                go func() {
                        scanner := bufio.NewScanner(stdout)
                        for scanner.Scan() {
                                line := decodeLine(scanner.Bytes())
                                if strings.HasPrefix(line, "[download]") && strings.Contains(line, "%") {
                                        parts := strings.Fields(line)
                                        for _, p := range parts {
                                                if strings.HasSuffix(p, "%") {
                                                        percent := strings.TrimSuffix(p, "%")
                                                        if f, err := strconv.ParseFloat(percent, 64); err == nil {
                                                                a.downloadBar.SetValue(f / 100)
                                                        }
                                                }
                                        }
                                }
                                a.updateChan <- LogEntry{line, "info"}
                        }
                }()

                // Обработка stderr
                go func() {
                        scanner := bufio.NewScanner(stderr)
                        for scanner.Scan() {
                                line := decodeLine(scanner.Bytes())
                                kind := "info"
                                if strings.Contains(line, "ERROR:") {
                                        kind = "error"
                                } else if strings.Contains(line, "WARNING:") {
                                        kind = "warn"
                                }
                                a.updateChan <- LogEntry{line, kind}
                        }
                }()

                cmd.Wait()

                // Сохраняем описание
                descFile := filepath.Join(a.taskFolder, sanitize(v.Title)+"_description.txt")
                content := fmt.Sprintf("Название: %s\nURL: %s\nОписание:\n%s", v.Title, v.URL, v.Description)
                os.WriteFile(descFile, []byte(content), 0644)

                a.updateChan <- LogEntry{fmt.Sprintf("✅ Загружено: %s", v.Title), "success"}
                a.downloadBar.SetValue(float64(i+1) / float64(len(a.videos)))
        }

        a.downloadBar.Hide()
        a.updateChan <- LogEntry{"Все загрузки завершены!", "success"}
}

func (a *App) getVideoMeta(videoURL string) (string, string) {
        cmd := exec.Command("yt-dlp", "--skip-download", "--print-json", videoURL)
        hideCmdWindow(cmd)

        output, err := cmd.CombinedOutput()
        if err != nil {
                return "Без названия", "Описание отсутствует"
        }

        var data map[string]interface{}
        if err := json.Unmarshal(output, &data); err != nil {
                return "Без названия", "Описание отсутствует"
        }

        title, _ := data["title"].(string)
        desc, _ := data["description"].(string)
        if title == "" {
                title = "Без названия"
        }
        if desc == "" {
                desc = "Описание отсутствует"
        }
        return title, desc
}

// ------------------- утилиты -------------------

func sanitize(name string) string {
        invalid := []string{"<", ">", ":", "\"", "/", "\\", "|", "?", "*"}
        for _, c := range invalid {
                name = strings.ReplaceAll(name, c, "_")
        }
        return name
}

// Скрываем окно терминала на Windows, на других платформах пропускаем
func hideCmdWindow(cmd *exec.Cmd) {
        if runtime.GOOS == "windows" {
                // Эта структура есть только в Windows
                cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
        }
}

// Декодируем строку в правильной кодировке
func decodeLine(lineBytes []byte) string {
        if runtime.GOOS == "windows" {
                // Перекодируем CP866 → UTF-8
                if b, n, err := transform.Bytes(charmap.CodePage866.NewDecoder(), lineBytes); err == nil {
                        return string(b[:n])
                }
        }
        // macOS/Linux — уже UTF-8
        return string(lineBytes)
}