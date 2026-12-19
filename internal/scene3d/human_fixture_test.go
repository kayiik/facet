package scene3d

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"testing"
)

// #121 human/motion fixture: generated in-repo (rights clean), both actors
// import with verified hashes, hip/knee/ankle deformation inspected.

type fixtureManifest struct {
	Rights struct {
		Basis      string `json:"basis"`
		Provenance string `json:"provenance"`
	} `json:"rights"`
	Scale struct {
		Units         string  `json:"units"`
		HeroHeightM   float64 `json:"hero_height_m"`
		PartnerHeight float64 `json:"partner_height_m"`
	} `json:"scale"`
	Joints []string `json:"joints"`
	Clips  []struct {
		ID             string  `json:"id"`
		DurationSecond float64 `json:"duration_seconds"`
		Frames         [2]int  `json:"frames"`
	} `json:"clips"`
	Assets []struct {
		ID     string `json:"id"`
		Path   string `json:"path"`
		Kind   string `json:"kind"`
		SHA256 string `json:"sha256"`
	} `json:"assets"`
}

type gltf struct {
	Nodes []struct {
		Name string `json:"name"`
	} `json:"nodes"`
	Skins []struct {
		Joints []int `json:"joints"`
	} `json:"skins"`
	Animations []struct {
		Name     string `json:"name"`
		Channels []struct {
			Target struct {
				Node int    `json:"node"`
				Path string `json:"path"`
			} `json:"target"`
		} `json:"channels"`
	} `json:"animations"`
	Accessors []struct {
		Min []float64 `json:"min"`
		Max []float64 `json:"max"`
	} `json:"accessors"`
}

func fixtureDir() string { return filepath.Join("..", "..", "fixtures", "human-motion") }

func TestHumanMotionFixture(t *testing.T) {
	dir := fixtureDir()
	data, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m fixtureManifest
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	if m.Rights.Basis == "" || m.Rights.Provenance == "" {
		t.Fatal("rights basis and provenance must be documented")
	}
	if m.Scale.Units != "meters" || m.Scale.HeroHeightM < 1.6 || m.Scale.HeroHeightM > 1.9 {
		t.Fatalf("realistic adult proportions required, got %+v", m.Scale)
	}
	for _, want := range []string{"hips", "thigh_L", "shin_L", "foot_L", "thigh_R", "shin_R", "foot_R", "head"} {
		found := false
		for _, j := range m.Joints {
			if j == want {
				found = true
			}
		}
		if !found {
			t.Fatalf("joint %s missing", want)
		}
	}
	// Both actors + ball import with verified hashes.
	assetBytes := map[string][]byte{}
	for _, a := range m.Assets {
		b, err := os.ReadFile(filepath.Join(dir, a.Path))
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(b)
		if hex.EncodeToString(sum[:]) != a.SHA256 {
			t.Fatalf("hash mismatch for %s", a.ID)
		}
		assetBytes[a.ID] = b
	}
	if len(assetBytes) != 3 {
		t.Fatalf("want hero, partner, ball; got %d assets", len(assetBytes))
	}
	// Scene record validates against the real asset bytes.
	sceneData, err := os.ReadFile(filepath.Join(dir, "scene3d.json"))
	if err != nil {
		t.Fatal(err)
	}
	scene, err := Parse(sceneData)
	if err != nil {
		t.Fatal(err)
	}
	if err := scene.Validate(assetBytes); err != nil {
		t.Fatal(err)
	}
	if len(scene.Actors) != 3 {
		t.Fatalf("want hero, partner, ball actors, got %d", len(scene.Actors))
	}
	// Clips run/plant/kick with sane bounds.
	wantClips := map[string]bool{"run": false, "plant": false, "kick": false}
	for _, c := range m.Clips {
		if _, ok := wantClips[c.ID]; ok {
			wantClips[c.ID] = true
		}
		if c.Frames[1] <= c.Frames[0] || c.DurationSecond <= 0 {
			t.Fatalf("clip %s bad bounds %+v", c.ID, c)
		}
	}
	for id, ok := range wantClips {
		if !ok {
			t.Fatalf("clip %s missing", id)
		}
	}
	// Deformation inspection: each actor glTF has a skin over the named
	// joints and every clip animates hip (thigh), knee (shin), ankle (foot).
	for _, id := range []string{"hero-rig", "partner-rig"} {
		var g gltf
		if err := json.Unmarshal(assetBytes[id], &g); err != nil {
			t.Fatal(err)
		}
		if len(g.Skins) != 1 || len(g.Skins[0].Joints) != len(m.Joints) {
			t.Fatalf("%s skin joints mismatch", id)
		}
		for _, anim := range g.Animations {
			animated := map[string]bool{}
			for _, ch := range anim.Channels {
				animated[g.Nodes[ch.Target.Node].Name] = true
			}
			for _, joint := range []string{"thigh_R", "shin_R", "foot_R", "thigh_L", "shin_L", "foot_L"} {
				if !animated[joint] {
					t.Fatalf("%s clip %s does not deform %s", id, anim.Name, joint)
				}
			}
		}
		if len(g.Animations) != 3 {
			t.Fatalf("%s want run/plant/kick animations, got %d", id, len(g.Animations))
		}
	}
	// Still and motion samples present and non-trivial.
	for _, sample := range []string{"still.svg", "motion.svg"} {
		b, err := os.ReadFile(filepath.Join(dir, sample))
		if err != nil || len(b) < 500 {
			t.Fatalf("sample %s missing/trivial: %v %d bytes", sample, err, len(b))
		}
	}
	// Partner is a compatible second actor: same joints/clips, near scale.
	if math.Abs(m.Scale.HeroHeightM-m.Scale.PartnerHeight) > 0.15 {
		t.Fatal("partner proportions must stay compatible")
	}
}
