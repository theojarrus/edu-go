FROM scratch
COPY streamgo /streamgo
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/streamgo"]
