FROM golang:1.27.5-alpine@sha256:116c17d8c68fa18fe4d06e6701246279c4640780f2b45d91282fa33b3bc8e3b1 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download && go mod verify
COPY main.go config.go ./
COPY internal/ internal/
RUN CGO_ENABLED=0 go build -mod=readonly -tags=nomsgpack -trimpath -o /covid-summary-api .

FROM scratch
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=build /covid-summary-api /covid-summary-api
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/covid-summary-api"]
