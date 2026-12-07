FROM ubuntu:24.04

COPY install-linux-deps.sh /tmp/install-linux-deps.sh
RUN sed -i 's/\r$//' /tmp/install-linux-deps.sh \
    && bash /tmp/install-linux-deps.sh \
    && rm -f /tmp/install-linux-deps.sh
