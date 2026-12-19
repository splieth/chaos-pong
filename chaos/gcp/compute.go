package gcp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
)

const (
	computeEndpoint = "https://compute.googleapis.com"
	computeScope    = "https://www.googleapis.com/auth/compute"
)

// compute is the small part of the Compute Engine API that the provider
// uses. Google's own client would add tens of megabytes to the binaries.
type compute struct {
	http     *http.Client
	endpoint string
}

type instance struct {
	Name   string            `json:"name"`
	Status string            `json:"status"`
	Labels map[string]string `json:"labels"`
}

// list returns all instances of a zone.
func (c *compute) list(ctx context.Context, project, zone string) ([]instance, error) {
	var instances []instance
	path := instancesPath(project, zone)
	for {
		var page struct {
			Items         []instance `json:"items"`
			NextPageToken string     `json:"nextPageToken"`
		}
		if err := c.call(ctx, http.MethodGet, path, nil, &page); err != nil {
			return nil, err
		}
		instances = append(instances, page.Items...)
		if page.NextPageToken == "" {
			return instances, nil
		}
		path = instancesPath(project, zone) + "?pageToken=" + url.QueryEscape(page.NextPageToken)
	}
}

// delete returns as soon as GCP has accepted the request.
func (c *compute) delete(ctx context.Context, project, zone, name string) error {
	return c.call(ctx, http.MethodDelete, instancesPath(project, zone, name), nil, nil)
}

// granted returns the permissions the credentials have on an instance, out
// of the ones asked for.
func (c *compute) granted(ctx context.Context, project, zone, name string, permissions ...string) ([]string, error) {
	type list struct {
		Permissions []string `json:"permissions"`
	}
	var granted list
	err := c.call(ctx, http.MethodPost, instancesPath(project, zone, name, "testIamPermissions"), list{permissions}, &granted)
	return granted.Permissions, err
}

func instancesPath(project, zone string, more ...string) string {
	path := "/compute/v1/projects/" + url.PathEscape(project) + "/zones/" + url.PathEscape(zone) + "/instances"
	for _, part := range more {
		path += "/" + url.PathEscape(part)
	}
	return path
}

// call sends input as JSON, if there is any, and reads the answer into
// output, if that is wanted.
func (c *compute) call(ctx context.Context, method, path string, input, output any) error {
	var body io.Reader
	if input != nil {
		encoded, err := json.Marshal(input)
		if err != nil {
			return err
		}
		body = bytes.NewReader(encoded)
	}
	request, err := http.NewRequestWithContext(ctx, method, c.endpoint+path, body)
	if err != nil {
		return err
	}
	if input != nil {
		request.Header.Set("Content-Type", "application/json")
	}

	response, err := c.http.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	answer, err := io.ReadAll(response.Body)
	if err != nil {
		return err
	}
	if response.StatusCode >= 300 {
		return apiError(response.Status, answer)
	}
	if output == nil {
		return nil
	}
	return json.Unmarshal(answer, output)
}

// apiError prefers the message GCP puts into the answer.
func apiError(status string, answer []byte) error {
	var failure struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(answer, &failure) == nil && failure.Error.Message != "" {
		return fmt.Errorf("%s (%s)", failure.Error.Message, status)
	}
	return fmt.Errorf("GCP answered %s", status)
}
