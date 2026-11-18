from flask import Flask

server = Flask(__name__)

if __name__ == "__main__":
    init_db()
    server.run(host="0.0.0.0", port=7000)
