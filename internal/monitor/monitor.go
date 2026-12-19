package monitor

type Monitor struct {
	ID   int64  `yaml:"-"`
	Name string `yaml:"name"`
	URL  string `yaml:"url"`
}
