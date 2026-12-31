package camera

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
)

// take asks the camera for a still picture. Cameras answer 401 first and say how they want the password.
func (service *service) take(ctx context.Context, camera *camera) ([]byte, error) {
	photo, challenges, err := service.get(ctx, camera, "")
	if err != nil || challenges == nil {
		return photo, err
	}
	credentials := service.access.Credentials()
	if credentials == nil {
		return nil, errors.New("the camera asks for a password and the box has none")
	}
	authorization, err := authorize(challenges, *credentials, camera.target.RequestURI())
	if err != nil {
		return nil, err
	}
	if photo, challenges, err = service.get(ctx, camera, authorization); err == nil && challenges != nil {
		return nil, errors.New("the camera does not accept the user or password")
	}
	return photo, err
}

// get returns the picture, or how the camera wants to be asked.
func (service *service) get(ctx context.Context, camera *camera, authorization string) (photo []byte, challenges []string, err error) {
	target := url.URL{Scheme: "http", Host: camera.address, Path: camera.target.Path, RawPath: camera.target.RawPath, RawQuery: camera.target.RawQuery}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return nil, nil, err
	}
	if authorization != "" {
		request.Header.Set("Authorization", authorization)
	}
	response, err := service.client.Do(request)
	if err != nil {
		return nil, nil, fmt.Errorf("the camera did not answer: %w", withoutURL(err))
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusUnauthorized {
		return nil, append([]string{}, response.Header.Values("WWW-Authenticate")...), nil
	}
	if response.StatusCode != http.StatusOK {
		return nil, nil, fmt.Errorf("the camera answered HTTP %d", response.StatusCode)
	}
	photo, err = io.ReadAll(io.LimitReader(response.Body, maxPhotoBytes+1))
	switch {
	case err != nil:
		return nil, nil, errors.New("the picture was cut short")
	case len(photo) > maxPhotoBytes:
		return nil, nil, fmt.Errorf("the picture is over %d MB", maxPhotoBytes>>20)
	case !bytes.HasPrefix(photo, []byte{0xff, 0xd8, 0xff}):
		// Usually its login page: the path is not the one of a still picture.
		return nil, nil, errors.New("the camera did not answer with a JPEG picture, check its path")
	}
	return photo, nil, nil
}

func (service *service) upload(ctx context.Context, target string, photo []byte) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodPut, target, bytes.NewReader(photo))
	if err != nil {
		return rejected("uploadUrl is not valid")
	}
	request.Header.Set("Content-Type", "image/jpeg")
	response, err := service.client.Do(request)
	if err != nil {
		return fmt.Errorf("upload the picture: %w", withoutURL(err))
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK && response.StatusCode != http.StatusCreated && response.StatusCode != http.StatusNoContent {
		return fmt.Errorf("upload the picture: HTTP %d", response.StatusCode)
	}
	return nil
}

// withoutURL keeps only the cause: a url.Error quotes the link, which is itself the permission to write.
func withoutURL(err error) error {
	var urlError *url.Error
	if errors.As(err, &urlError) {
		return urlError.Err
	}
	return err
}
