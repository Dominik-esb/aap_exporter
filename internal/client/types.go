package client

// JobTemplate is an AAP job template record.
type JobTemplate struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
	SummaryFields struct {
		Organization struct {
			ID   int    `json:"id"`
			Name string `json:"name"`
		} `json:"organization"`
	} `json:"summary_fields"`
}

// Organization is an AAP organization record.
type Organization struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

// Job is a completed AAP job record.
type Job struct {
	ID      int     `json:"id"`
	Elapsed float64 `json:"elapsed"`
	SummaryFields struct {
		Organization struct {
			Name string `json:"name"`
		} `json:"organization"`
		JobTemplate struct {
			Name string `json:"name"`
		} `json:"job_template"`
	} `json:"summary_fields"`
}

// Instance is an AAP execution or control node.
type Instance struct {
	Hostname         string  `json:"hostname"`
	NodeType         string  `json:"node_type"`
	Version          string  `json:"version"`
	Enabled          bool    `json:"enabled"`
	Capacity         float64 `json:"capacity"`
	ConsumedCapacity float64 `json:"consumed_capacity"`
	CPU              float64 `json:"cpu"`
	Memory           int64   `json:"memory"`
}

// AAPConfig holds platform config returned by /config/.
type AAPConfig struct {
	Version     string `json:"version"`
	LicenseInfo struct {
		LicenseType      string  `json:"license_type"`
		TimeRemaining    float64 `json:"time_remaining"`
		InstanceCount    int     `json:"instance_count"`
		FreeInstances    int     `json:"free_instances"`
		CurrentInstances int     `json:"current_instances"`
	} `json:"license_info"`
}
