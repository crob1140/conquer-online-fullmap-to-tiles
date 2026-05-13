package main

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"unicode/utf16"
)

func main() {
	if len(os.Args) != 4 {
		fmt.Println("Usage:")
		fmt.Println("  conquer-tile-writer <root-directory> <tiles.json> <input.png>")
		os.Exit(1)
	}

	rootDir := os.Args[1]
	jsonPath := os.Args[2]
	inputPNGPath := os.Args[3]

	grid, err := readGrid(jsonPath)
	if err != nil {
		exitErr(err)
	}

	if len(grid) == 0 || len(grid[0]) == 0 {
		exitErr(fmt.Errorf("JSON grid is empty"))
	}

	rows := len(grid)
	cols := len(grid[0])
	totalTiles := rows * cols

	fmt.Printf("Loaded grid: %d rows x %d columns = %d tiles\n", rows, cols, totalTiles)

	img, err := openImage(inputPNGPath)
	if err != nil {
		exitErr(err)
	}

	bounds := img.Bounds()
	fullWidth := bounds.Dx()
	fullHeight := bounds.Dy()

	if fullWidth%cols != 0 {
		exitErr(fmt.Errorf("PNG width %d is not divisible by %d columns", fullWidth, cols))
	}

	if fullHeight%rows != 0 {
		exitErr(fmt.Errorf("PNG height %d is not divisible by %d rows", fullHeight, rows))
	}

	tileWidth := fullWidth / cols
	tileHeight := fullHeight / rows

	fmt.Printf("Input PNG size: %dx%d\n", fullWidth, fullHeight)
	fmt.Printf("Tile size: %dx%d\n", tileWidth, tileHeight)

	tempDir, err := os.MkdirTemp("", "conquer-tile-writer-*")
	if err != nil {
		exitErr(err)
	}
	defer os.RemoveAll(tempDir)

	fmt.Println("Slicing PNG and writing DDS tiles...")

	written := 0

	for y, row := range grid {
		if len(row) != cols {
			exitErr(fmt.Errorf("row %d has %d columns, expected %d", y, len(row), cols))
		}

		for x, relativeDDSPath := range row {
			if relativeDDSPath == "" {
				exitErr(fmt.Errorf("empty DDS path at row %d, col %d", y, x))
			}

			written++

			fullDDSPath := filepath.Join(rootDir, filepath.FromSlash(relativeDDSPath))

			compression := detectDDSCompression(fullDDSPath)
			if compression == "" {
				compression = "dxt1"
			}

			fmt.Printf(
				"[%d/%d] row %d, col %d -> %s using %s\n",
				written,
				totalTiles,
				y,
				x,
				relativeDDSPath,
				compression,
			)

			tilePNGPath := filepath.Join(tempDir, fmt.Sprintf("tile_%04d_%04d.png", y, x))

			err := writeTilePNG(img, x, y, tileWidth, tileHeight, tilePNGPath)
			if err != nil {
				exitErr(fmt.Errorf("failed writing temporary PNG for row %d, col %d: %w", y, x, err))
			}

			err = os.MkdirAll(filepath.Dir(fullDDSPath), 0755)
			if err != nil {
				exitErr(err)
			}

			err = convertPNGToDDS(tilePNGPath, fullDDSPath, compression)
			if err != nil {
				exitErr(fmt.Errorf("failed writing DDS %s: %w", fullDDSPath, err))
			}
		}
	}

	fmt.Println("Done.")
}

func readGrid(path string) ([][]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	// UTF-8 BOM
	if len(data) >= 3 && data[0] == 0xEF && data[1] == 0xBB && data[2] == 0xBF {
		data = data[3:]
	}

	// UTF-16 LE BOM
	if len(data) >= 2 && data[0] == 0xFF && data[1] == 0xFE {
		u16 := make([]uint16, 0, (len(data)-2)/2)

		for i := 2; i+1 < len(data); i += 2 {
			u16 = append(u16, uint16(data[i])|uint16(data[i+1])<<8)
		}

		data = []byte(string(utf16.Decode(u16)))
	}

	// UTF-16 BE BOM
	if len(data) >= 2 && data[0] == 0xFE && data[1] == 0xFF {
		u16 := make([]uint16, 0, (len(data)-2)/2)

		for i := 2; i+1 < len(data); i += 2 {
			u16 = append(u16, uint16(data[i+1])|uint16(data[i])<<8)
		}

		data = []byte(string(utf16.Decode(u16)))
	}

	var grid [][]string

	err = json.Unmarshal(data, &grid)
	if err != nil {
		return nil, err
	}

	return grid, nil
}

func openImage(path string) (image.Image, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	img, _, err := image.Decode(file)
	if err != nil {
		return nil, err
	}

	return img, nil
}

func writeTilePNG(
	source image.Image,
	tileX int,
	tileY int,
	tileWidth int,
	tileHeight int,
	outputPath string,
) error {
	srcRect := image.Rect(
		tileX*tileWidth,
		tileY*tileHeight,
		(tileX+1)*tileWidth,
		(tileY+1)*tileHeight,
	)

	tile := image.NewNRGBA(image.Rect(0, 0, tileWidth, tileHeight))

	draw.Draw(
		tile,
		tile.Bounds(),
		source,
		srcRect.Min,
		draw.Src,
	)

	outFile, err := os.Create(outputPath)
	if err != nil {
		return err
	}
	defer outFile.Close()

	return png.Encode(outFile, tile)
}

func convertPNGToDDS(inputPNGPath string, outputDDSPath string, compression string) error {
	cmd := exec.Command(
		"magick",
		inputPNGPath,
		"-define",
		"dds:compression="+compression,
		outputDDSPath,
	)

	output, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%v\n%s", err, string(output))
	}

	return nil
}

func detectDDSCompression(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}

	if len(data) < 128 {
		return ""
	}

	if string(data[0:4]) != "DDS " {
		return ""
	}

	fourCC := string(data[84:88])
	fourCC = strings.TrimRight(fourCC, "\x00 ")

	switch fourCC {
	case "DXT1":
		return "dxt1"
	case "DXT3":
		return "dxt3"
	case "DXT5":
		return "dxt5"
	case "DX10":
		return detectDX10Compression(data)
	default:
		return ""
	}
}

func detectDX10Compression(data []byte) string {
	if len(data) < 132 {
		return ""
	}

	dxgiFormat := binary.LittleEndian.Uint32(data[128:132])

	switch dxgiFormat {
	case 71, 72:
		return "dxt1"
	case 74, 75:
		return "dxt3"
	case 77, 78:
		return "dxt5"
	default:
		return ""
	}
}

func exitErr(err error) {
	fmt.Fprintln(os.Stderr, "error:", err)
	os.Exit(1)
}